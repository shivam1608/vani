package twilio

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/shivam1608/vani/backend/internal/auth"
	"github.com/shivam1608/vani/backend/internal/store"
)

type Service interface {
	CreateCall(ctx context.Context, account *store.Account, params map[string]string) (*store.Call, error)
	ListCalls(account *store.Account, limit, offset int, filters map[string]string) ([]store.Call, error)
	GetCall(account *store.Account, sid string) (*store.Call, error)
	UpdateCall(ctx context.Context, account *store.Account, sid string, params map[string]string) (*store.Call, error)
	HangupCall(ctx context.Context, account *store.Account, sid string) error
}

type API struct {
	auth  *auth.Manager
	svc   Service
	store *store.Store
}

func New(a *auth.Manager, svc Service, st *store.Store) http.Handler {
	api := &API{auth: a, svc: svc, store: st}
	mux := http.NewServeMux()
	// /v1 is the public path. Keep the Twilio-style date path as a hidden alias
	// so existing clients keep working.
	for _, prefix := range []string{"/v1", "/2010-04-01"} {
		mux.HandleFunc("GET "+prefix+"/Accounts/{accountSid}", api.withAccount(api.handleAccount))
		mux.HandleFunc("GET "+prefix+"/Accounts/{accountSid}/Calls", api.withAccount(api.handleListCalls))
		mux.HandleFunc("GET "+prefix+"/Accounts/{accountSid}/Calls.json", api.withAccount(api.handleListCalls))
		mux.HandleFunc("POST "+prefix+"/Accounts/{accountSid}/Calls", api.withAccount(api.handleCreateCall))
		mux.HandleFunc("POST "+prefix+"/Accounts/{accountSid}/Calls.json", api.withAccount(api.handleCreateCall))
		mux.HandleFunc("GET "+prefix+"/Accounts/{accountSid}/Calls/{callSid}", api.withAccount(api.handleGetCall))
		mux.HandleFunc("POST "+prefix+"/Accounts/{accountSid}/Calls/{callSid}", api.withAccount(api.handleUpdateCall))
		mux.HandleFunc("GET "+prefix+"/Accounts/{accountSid}/Calls/{callSid}/Recordings", api.withAccount(api.handleListRecordings))
		mux.HandleFunc("GET "+prefix+"/Accounts/{accountSid}/Calls/{callSid}/Recordings.json", api.withAccount(api.handleListRecordings))
	}
	return mux
}

type accountHandler func(w http.ResponseWriter, r *http.Request, account *store.Account)

func (api *API) withAccount(next accountHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		account, err := api.auth.AuthenticateAPI(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, 20003, "Authenticate")
			return
		}
		pathSID := stripJSON(r.PathValue("accountSid"))
		if pathSID != account.SID {
			writeError(w, http.StatusNotFound, 20404, "The requested resource was not found")
			return
		}
		next(w, r, account)
	}
}

func (api *API) handleAccount(w http.ResponseWriter, r *http.Request, account *store.Account) {
	token, err := api.store.AuthToken(account)
	if err != nil {
		writeError(w, http.StatusInternalServerError, 20500, "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sid":           account.SID,
		"friendly_name": account.FriendlyName,
		"status":        "active",
		"type":          "Full",
		"auth_token":    token,
		"date_created":  twilioTime(account.CreatedAt),
		"date_updated":  twilioTime(account.CreatedAt),
		"uri":           fmt.Sprintf("/v1/Accounts/%s.json", account.SID),
	})
}

func (api *API) handleCreateCall(w http.ResponseWriter, r *http.Request, account *store.Account) {
	params, err := requestParams(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, 20001, "Invalid form data")
		return
	}
	call, err := api.svc.CreateCall(r.Context(), account, params)
	if err != nil {
		writeError(w, http.StatusBadRequest, 21211, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, callResource(call))
}

func (api *API) handleListCalls(w http.ResponseWriter, r *http.Request, account *store.Account) {
	pageSize := 50
	if v, err := strconv.Atoi(r.URL.Query().Get("PageSize")); err == nil && v > 0 && v <= 1000 {
		pageSize = v
	}
	page := 0
	if v, err := strconv.Atoi(r.URL.Query().Get("Page")); err == nil && v >= 0 {
		page = v
	}
	filters := map[string]string{}
	for _, key := range []string{"To", "From", "Status", "Direction"} {
		if v := r.URL.Query().Get(key); v != "" {
			filters[strings.ToLower(key)] = v
		}
	}
	calls, err := api.svc.ListCalls(account, pageSize, page*pageSize, filters)
	if err != nil {
		writeError(w, http.StatusInternalServerError, 20500, "Internal server error")
		return
	}
	resources := make([]map[string]any, 0, len(calls))
	for i := range calls {
		resources = append(resources, callResource(&calls[i]))
	}
	base := fmt.Sprintf("/v1/Accounts/%s/Calls.json", account.SID)
	next := ""
	if len(calls) == pageSize {
		next = fmt.Sprintf("%s?PageSize=%d&Page=%d", base, pageSize, page+1)
	}
	prev := ""
	if page > 0 {
		prev = fmt.Sprintf("%s?PageSize=%d&Page=%d", base, pageSize, page-1)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"calls":             resources,
		"first_page_uri":    fmt.Sprintf("%s?PageSize=%d&Page=0", base, pageSize),
		"next_page_uri":     next,
		"previous_page_uri": prev,
		"page":              page,
		"page_size":         pageSize,
		"uri":               fmt.Sprintf("%s?PageSize=%d&Page=%d", base, pageSize, page),
	})
}

func (api *API) handleGetCall(w http.ResponseWriter, r *http.Request, account *store.Account) {
	sid := stripJSON(r.PathValue("callSid"))
	call, err := api.svc.GetCall(account, sid)
	if err != nil {
		writeError(w, http.StatusNotFound, 20404, "The requested resource was not found")
		return
	}
	writeJSON(w, http.StatusOK, callResource(call))
}

func (api *API) handleUpdateCall(w http.ResponseWriter, r *http.Request, account *store.Account) {
	sid := stripJSON(r.PathValue("callSid"))
	params, err := requestParams(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, 20001, "Invalid form data")
		return
	}
	call, err := api.svc.UpdateCall(r.Context(), account, sid, params)
	if err != nil {
		if err == store.ErrNotFound {
			writeError(w, http.StatusNotFound, 20404, "The requested resource was not found")
			return
		}
		writeError(w, http.StatusBadRequest, 21220, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, callResource(call))
}

func (api *API) handleListRecordings(w http.ResponseWriter, r *http.Request, account *store.Account) {
	callSID := stripJSON(r.PathValue("callSid"))
	if _, err := api.svc.GetCall(account, callSID); err != nil {
		writeError(w, http.StatusNotFound, 20404, "The requested resource was not found")
		return
	}
	recordings, err := api.store.ListRecordings(callSID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, 20500, "Internal server error")
		return
	}
	items := make([]map[string]any, 0, len(recordings))
	for _, rec := range recordings {
		items = append(items, map[string]any{
			"sid":          rec.SID,
			"call_sid":     rec.CallSID,
			"account_sid":  rec.AccountSID,
			"duration":     strconv.Itoa(rec.Duration),
			"date_created": twilioTime(rec.CreatedAt),
			"uri":          fmt.Sprintf("/v1/Accounts/%s/Calls/%s/Recordings/%s.json", rec.AccountSID, rec.CallSID, rec.SID),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"recordings": items})
}

func requestParams(r *http.Request) (map[string]string, error) {
	params := map[string]string{}
	if strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		var raw map[string]any
		defer r.Body.Close()
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&raw); err != nil {
			return nil, err
		}
		for key, value := range raw {
			switch v := value.(type) {
			case string:
				params[key] = v
			case float64:
				params[key] = strconv.FormatFloat(v, 'f', -1, 64)
			case bool:
				params[key] = strconv.FormatBool(v)
			}
		}
		return params, nil
	}
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	for key, values := range r.PostForm {
		if len(values) > 0 {
			params[key] = values[0]
		}
	}
	return params, nil
}

func callResource(call *store.Call) map[string]any {
	status := call.Status
	if status == "" {
		status = "queued"
	}
	resource := map[string]any{
		"sid":             call.SID,
		"account_sid":     call.AccountSID,
		"parent_call_sid": nil,
		"to":              call.To,
		"to_formatted":    call.To,
		"from":            call.From,
		"from_formatted":  call.From,
		"status":          status,
		"direction":       call.Direction,
		"api_version":     "v1",
		"date_created":    twilioTime(call.CreatedAt),
		"date_updated":    twilioTime(call.UpdatedAt),
		"start_time":      nil,
		"end_time":        nil,
		"duration":        strconv.Itoa(call.Duration),
		"price":           nil,
		"price_unit":      "USD",
		"uri":             fmt.Sprintf("/v1/Accounts/%s/Calls/%s.json", call.AccountSID, call.SID),
		"subresource_uris": map[string]string{
			"recordings": fmt.Sprintf("/v1/Accounts/%s/Calls/%s/Recordings.json", call.AccountSID, call.SID),
		},
	}
	if call.ParentSID != "" {
		resource["parent_call_sid"] = call.ParentSID
	}
	if call.StartedAt != nil {
		resource["start_time"] = twilioTime(*call.StartedAt)
	}
	if call.EndedAt != nil {
		resource["end_time"] = twilioTime(*call.EndedAt)
	}
	return resource
}

func twilioTime(t time.Time) string {
	return t.UTC().Format("Mon, 02 Jan 2006 15:04:05 -0700")
}

func stripJSON(value string) string {
	return strings.TrimSuffix(value, ".json")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status, code int, message string) {
	writeJSON(w, status, map[string]any{
		"code":      code,
		"message":   message,
		"status":    status,
		"more_info": fmt.Sprintf("https://www.twilio.com/docs/errors/%d", code),
	})
}
