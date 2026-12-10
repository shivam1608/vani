package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/shivam1608/vani/backend/internal/secret"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	db  *sql.DB
	box *secret.Box
}

type Admin struct {
	ID           int64
	Username     string
	PasswordHash string
	CreatedAt    time.Time
}

type Account struct {
	ID            int64
	SID           string
	FriendlyName  string
	AuthTokenHash string
	AuthTokenEnc  []byte
	CreatedAt     time.Time
}

type APIKey struct {
	ID         int64
	SID        string
	AccountSID string
	Label      string
	SecretHash string
	SecretEnc  []byte
	Scopes     []string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
}

type Call struct {
	ID                   int64
	SID                  string
	AccountSID           string
	ParentSID            string
	From                 string
	To                   string
	Direction            string
	Status               string
	TwiML                string
	URL                  string
	StatusCallback       string
	StatusCallbackMethod string
	StreamURL            string
	Error                string
	Metadata             map[string]any
	Record               bool
	CreatedAt            time.Time
	UpdatedAt            time.Time
	StartedAt            *time.Time
	AnsweredAt           *time.Time
	EndedAt              *time.Time
	Duration             int
}

type Recording struct {
	ID         int64
	SID        string
	CallSID    string
	AccountSID string
	Path       string
	Duration   int
	CreatedAt  time.Time
}

type Route struct {
	ID           int64     `json:"id"`
	Direction    string    `json:"direction"`
	Name         string    `json:"name"`
	Enabled      bool      `json:"enabled"`
	Priority     int       `json:"priority"`
	FromMode     string    `json:"from_mode"`
	MatchFrom    string    `json:"match_from"`
	ToMode       string    `json:"to_mode"`
	MatchTo      string    `json:"match_to"`
	Action       string    `json:"action"`
	StreamURL    string    `json:"stream_url"`
	TwiMLURL     string    `json:"twiml_url"`
	InlineTwiML  string    `json:"inline_twiml"`
	RejectReason string    `json:"reject_reason"`
	SIPURI       string    `json:"sip_uri"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func Open(path string, box *secret.Box) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	st := &Store{db: db, box: box}
	if err := st.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	_ = os.Chmod(path, 0o600)
	return st, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value BLOB NOT NULL,
  encrypted INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS admins (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
  id TEXT PRIMARY KEY,
  admin_id INTEGER NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS accounts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  sid TEXT NOT NULL UNIQUE,
  friendly_name TEXT NOT NULL,
  auth_token_hash TEXT NOT NULL,
  auth_token_enc BLOB NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS api_keys (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  sid TEXT NOT NULL UNIQUE,
  account_sid TEXT NOT NULL,
  label TEXT NOT NULL,
  secret_hash TEXT NOT NULL,
  secret_enc BLOB NOT NULL,
  scopes TEXT NOT NULL DEFAULT 'api',
  created_at INTEGER NOT NULL,
  last_used_at INTEGER,
  revoked_at INTEGER
);
CREATE TABLE IF NOT EXISTS calls (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  sid TEXT NOT NULL UNIQUE,
  account_sid TEXT NOT NULL,
  parent_sid TEXT NOT NULL DEFAULT '',
  from_number TEXT NOT NULL DEFAULT '',
  to_number TEXT NOT NULL DEFAULT '',
  direction TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'queued',
  twiml TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL DEFAULT '',
  status_callback TEXT NOT NULL DEFAULT '',
  status_callback_method TEXT NOT NULL DEFAULT 'POST',
  stream_url TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  metadata TEXT NOT NULL DEFAULT '{}',
  record INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  started_at INTEGER,
  answered_at INTEGER,
  ended_at INTEGER,
  duration INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_calls_created ON calls(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_calls_status ON calls(status);
CREATE INDEX IF NOT EXISTS idx_calls_from ON calls(from_number);
CREATE INDEX IF NOT EXISTS idx_calls_to ON calls(to_number);
CREATE TABLE IF NOT EXISTS events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts INTEGER NOT NULL,
  kind TEXT NOT NULL,
  call_sid TEXT NOT NULL DEFAULT '',
  data TEXT NOT NULL DEFAULT '{}'
);
CREATE TABLE IF NOT EXISTS recordings (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  sid TEXT NOT NULL UNIQUE,
  call_sid TEXT NOT NULL,
  account_sid TEXT NOT NULL,
  path TEXT NOT NULL,
  duration INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_recordings_call ON recordings(call_sid);
CREATE TABLE IF NOT EXISTS routes (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  direction TEXT NOT NULL,
  name TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  priority INTEGER NOT NULL DEFAULT 0,
  from_mode TEXT NOT NULL DEFAULT 'any',
  match_from TEXT NOT NULL DEFAULT '',
  to_mode TEXT NOT NULL DEFAULT 'any',
  match_to TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL DEFAULT 'fallback',
  stream_url TEXT NOT NULL DEFAULT '',
  twiml_url TEXT NOT NULL DEFAULT '',
  inline_twiml TEXT NOT NULL DEFAULT '',
  reject_reason TEXT NOT NULL DEFAULT '',
  sip_uri TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_routes_direction ON routes(direction, priority, id);
`
	_, err := s.db.Exec(schema)
	if err != nil {
		return err
	}
	// Additive migration for installs created before route scopes.
	_, _ = s.db.Exec(`ALTER TABLE routes ADD COLUMN sip_uri TEXT NOT NULL DEFAULT ''`)
	// Additive migration for installs created before API key scopes.
	_, _ = s.db.Exec(`ALTER TABLE api_keys ADD COLUMN scopes TEXT NOT NULL DEFAULT 'api'`)
	return nil
}

func now() int64 { return time.Now().Unix() }

func fromUnix(v int64) time.Time { return time.Unix(v, 0) }

func nullableUnix(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.Unix()
}

func scanNullTime(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0)
	return &t
}

/* ----------------------------- settings ----------------------------- */

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings(key,value,encrypted,updated_at) VALUES(?,?,0,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, encrypted=0, updated_at=excluded.updated_at`,
		key, []byte(value), now())
	return err
}

func (s *Store) GetSetting(key string) (string, bool, error) {
	var raw []byte
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=? AND encrypted=0`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(raw), true, nil
}

func (s *Store) SetSecretSetting(key, value string) error {
	blob, err := s.box.EncryptString(value, "setting:"+key)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings(key,value,encrypted,updated_at) VALUES(?,?,1,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, encrypted=1, updated_at=excluded.updated_at`,
		key, blob, now())
	return err
}

func (s *Store) GetSecretSetting(key string) (string, bool, error) {
	var raw []byte
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=? AND encrypted=1`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	value, err := s.box.DecryptString(raw, "setting:"+key)
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

func (s *Store) DeleteSetting(key string) error {
	_, err := s.db.Exec(`DELETE FROM settings WHERE key=?`, key)
	return err
}

/* ------------------------------ admins ------------------------------ */

func (s *Store) AdminCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM admins`).Scan(&n)
	return n, err
}

func (s *Store) CreateAdmin(username, passwordHash string) (*Admin, error) {
	res, err := s.db.Exec(`INSERT INTO admins(username,password_hash,created_at) VALUES(?,?,?)`,
		username, passwordHash, now())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &Admin{ID: id, Username: username, PasswordHash: passwordHash, CreatedAt: time.Now()}, nil
}

func (s *Store) GetAdminByUsername(username string) (*Admin, error) {
	row := s.db.QueryRow(`SELECT id,username,password_hash,created_at FROM admins WHERE username=?`, username)
	return scanAdmin(row)
}

func (s *Store) GetAdminByID(id int64) (*Admin, error) {
	row := s.db.QueryRow(`SELECT id,username,password_hash,created_at FROM admins WHERE id=?`, id)
	return scanAdmin(row)
}

func (s *Store) UpdateAdminUsername(id int64, username string) error {
	res, err := s.db.Exec(`UPDATE admins SET username=? WHERE id=?`, username, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateAdminPassword(id int64, passwordHash string) error {
	res, err := s.db.Exec(`UPDATE admins SET password_hash=? WHERE id=?`, passwordHash, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAdmin(row rowScanner) (*Admin, error) {
	var a Admin
	var created int64
	if err := row.Scan(&a.ID, &a.Username, &a.PasswordHash, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	a.CreatedAt = fromUnix(created)
	return &a, nil
}

func (s *Store) CreateSession(id string, adminID int64, expires time.Time) error {
	_, err := s.db.Exec(`INSERT INTO sessions(id,admin_id,created_at,expires_at) VALUES(?,?,?,?)`,
		id, adminID, now(), expires.Unix())
	return err
}

func (s *Store) GetSession(id string) (*Admin, error) {
	row := s.db.QueryRow(`SELECT a.id,a.username,a.password_hash,a.created_at
		FROM sessions s JOIN admins a ON a.id=s.admin_id
		WHERE s.id=? AND s.expires_at>?`, id, now())
	return scanAdmin(row)
}

func (s *Store) DeleteSession(id string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE id=?`, id)
	return err
}

func (s *Store) CleanupSessions() error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires_at<=?`, now())
	return err
}

/* ----------------------------- accounts ----------------------------- */

func (s *Store) AccountCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM accounts`).Scan(&n)
	return n, err
}

func (s *Store) CreateAccount(friendlyName string) (*Account, string, error) {
	sid := "AC" + secret.RandomHex(16)
	token := secret.RandomToken(32)
	hash := secret.HashSecret(token)
	enc, err := s.box.EncryptString(token, "account:"+sid)
	if err != nil {
		return nil, "", err
	}
	res, err := s.db.Exec(`INSERT INTO accounts(sid,friendly_name,auth_token_hash,auth_token_enc,created_at)
		VALUES(?,?,?,?,?)`, sid, friendlyName, hash, enc, now())
	if err != nil {
		return nil, "", err
	}
	id, _ := res.LastInsertId()
	return &Account{ID: id, SID: sid, FriendlyName: friendlyName, AuthTokenHash: hash, AuthTokenEnc: enc, CreatedAt: time.Now()}, token, nil
}

func (s *Store) FirstAccount() (*Account, error) {
	row := s.db.QueryRow(`SELECT id,sid,friendly_name,auth_token_hash,auth_token_enc,created_at
		FROM accounts ORDER BY id LIMIT 1`)
	return scanAccount(row)
}

func (s *Store) AccountBySID(sid string) (*Account, error) {
	row := s.db.QueryRow(`SELECT id,sid,friendly_name,auth_token_hash,auth_token_enc,created_at
		FROM accounts WHERE sid=?`, sid)
	return scanAccount(row)
}

func scanAccount(row rowScanner) (*Account, error) {
	var a Account
	var created int64
	if err := row.Scan(&a.ID, &a.SID, &a.FriendlyName, &a.AuthTokenHash, &a.AuthTokenEnc, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	a.CreatedAt = fromUnix(created)
	return &a, nil
}

func (s *Store) AuthToken(account *Account) (string, error) {
	return s.box.DecryptString(account.AuthTokenEnc, "account:"+account.SID)
}

func (s *Store) RotateAuthToken(accountSID string) (string, error) {
	acc, err := s.AccountBySID(accountSID)
	if err != nil {
		return "", err
	}
	token := secret.RandomToken(32)
	enc, err := s.box.EncryptString(token, "account:"+acc.SID)
	if err != nil {
		return "", err
	}
	_, err = s.db.Exec(`UPDATE accounts SET auth_token_hash=?, auth_token_enc=? WHERE sid=?`,
		secret.HashSecret(token), enc, accountSID)
	return token, err
}

func (s *Store) UpdateAccountName(sid, name string) error {
	_, err := s.db.Exec(`UPDATE accounts SET friendly_name=? WHERE sid=?`, name, sid)
	return err
}

/* ----------------------------- api keys ----------------------------- */

const apiKeyColumns = `id,sid,account_sid,label,secret_hash,secret_enc,scopes,created_at,last_used_at,revoked_at`

var apiKeyScopeOrder = []string{"api", "mcp", "control"}

func normalizeAPIKeyScopes(scopes []string) []string {
	allowed := map[string]bool{"api": true, "mcp": true, "control": true}
	seen := map[string]bool{}
	for _, scope := range scopes {
		scope = strings.ToLower(strings.TrimSpace(scope))
		if allowed[scope] {
			seen[scope] = true
		}
	}
	if len(seen) == 0 {
		seen["api"] = true
	}
	if seen["control"] {
		seen["mcp"] = true
	}
	out := make([]string, 0, len(seen))
	for _, scope := range apiKeyScopeOrder {
		if seen[scope] {
			out = append(out, scope)
		}
	}
	return out
}

func apiKeyScopesFromColumn(raw string) []string {
	return normalizeAPIKeyScopes(strings.Split(raw, ","))
}

func (k *APIKey) HasScope(scope string) bool {
	scope = strings.ToLower(strings.TrimSpace(scope))
	for _, candidate := range k.Scopes {
		if candidate == scope {
			return true
		}
	}
	return false
}

func scanAPIKey(row rowScanner) (*APIKey, error) {
	var k APIKey
	var scopes string
	var created int64
	var last, revoked sql.NullInt64
	if err := row.Scan(&k.ID, &k.SID, &k.AccountSID, &k.Label, &k.SecretHash, &k.SecretEnc,
		&scopes, &created, &last, &revoked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	k.Scopes = apiKeyScopesFromColumn(scopes)
	k.CreatedAt = fromUnix(created)
	k.LastUsedAt = scanNullTime(last)
	k.RevokedAt = scanNullTime(revoked)
	return &k, nil
}

func (s *Store) CreateAPIKey(accountSID, label string, scopes []string) (*APIKey, string, error) {
	sid := "SK" + secret.RandomHex(16)
	token := secret.RandomToken(32)
	enc, err := s.box.EncryptString(token, "apikey:"+sid)
	if err != nil {
		return nil, "", err
	}
	scopes = normalizeAPIKeyScopes(scopes)
	res, err := s.db.Exec(`INSERT INTO api_keys(sid,account_sid,label,secret_hash,secret_enc,scopes,created_at)
		VALUES(?,?,?,?,?,?,?)`, sid, accountSID, label, secret.HashSecret(token), enc,
		strings.Join(scopes, ","), now())
	if err != nil {
		return nil, "", err
	}
	id, _ := res.LastInsertId()
	return &APIKey{ID: id, SID: sid, AccountSID: accountSID, Label: label,
		SecretHash: secret.HashSecret(token), SecretEnc: enc, Scopes: scopes, CreatedAt: time.Now()}, token, nil
}

func (s *Store) ListAPIKeys(accountSID string) ([]APIKey, error) {
	rows, err := s.db.Query(`SELECT `+apiKeyColumns+`
		FROM api_keys WHERE account_sid=? ORDER BY id DESC`, accountSID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIKey
	for rows.Next() {
		key, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *key)
	}
	return out, rows.Err()
}

func (s *Store) FindAPIKey(sid string) (*APIKey, error) {
	row := s.db.QueryRow(`SELECT `+apiKeyColumns+` FROM api_keys WHERE sid=?`, sid)
	return scanAPIKey(row)
}

func (s *Store) FindAPIKeyBySecretHash(hash string) (*APIKey, error) {
	row := s.db.QueryRow(`SELECT `+apiKeyColumns+`
		FROM api_keys WHERE secret_hash=? AND revoked_at IS NULL ORDER BY id DESC LIMIT 1`, hash)
	return scanAPIKey(row)
}

func (s *Store) UpdateAPIKey(accountSID, sid, label string, scopes []string) (*APIKey, error) {
	scopes = normalizeAPIKeyScopes(scopes)
	res, err := s.db.Exec(`UPDATE api_keys SET label=?,scopes=?
		WHERE sid=? AND account_sid=? AND revoked_at IS NULL`,
		label, strings.Join(scopes, ","), sid, accountSID)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return s.FindAPIKey(sid)
}

func (s *Store) APIKeySecret(key *APIKey) (string, error) {
	return s.box.DecryptString(key.SecretEnc, "apikey:"+key.SID)
}

func (s *Store) TouchAPIKey(sid string) {
	_, _ = s.db.Exec(`UPDATE api_keys SET last_used_at=? WHERE sid=?`, now(), sid)
}

func (s *Store) RevokeAPIKey(accountSID, sid string) error {
	res, err := s.db.Exec(`UPDATE api_keys SET revoked_at=? WHERE sid=? AND account_sid=? AND revoked_at IS NULL`,
		now(), sid, accountSID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

/* ------------------------------ calls ------------------------------- */

const callColumns = `id,sid,account_sid,parent_sid,from_number,to_number,direction,status,
	twiml,url,status_callback,status_callback_method,stream_url,error,metadata,record,
	created_at,updated_at,started_at,answered_at,ended_at,duration`

func (s *Store) CreateCall(c *Call) error {
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now()
	}
	c.UpdatedAt = c.CreatedAt
	meta, _ := json.Marshal(c.Metadata)
	if len(meta) == 0 {
		meta = []byte("{}")
	}
	res, err := s.db.Exec(`INSERT INTO calls(sid,account_sid,parent_sid,from_number,to_number,direction,status,
		twiml,url,status_callback,status_callback_method,stream_url,error,metadata,record,
		created_at,updated_at,started_at,answered_at,ended_at,duration)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		c.SID, c.AccountSID, c.ParentSID, c.From, c.To, c.Direction, c.Status,
		c.TwiML, c.URL, c.StatusCallback, c.StatusCallbackMethod, c.StreamURL, c.Error,
		string(meta), boolInt(c.Record), c.CreatedAt.Unix(), c.UpdatedAt.Unix(),
		nullableUnix(c.StartedAt), nullableUnix(c.AnsweredAt), nullableUnix(c.EndedAt), c.Duration)
	if err != nil {
		return err
	}
	c.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) UpdateCall(c *Call) error {
	c.UpdatedAt = time.Now()
	meta, _ := json.Marshal(c.Metadata)
	if len(meta) == 0 {
		meta = []byte("{}")
	}
	_, err := s.db.Exec(`UPDATE calls SET parent_sid=?, from_number=?, to_number=?, direction=?, status=?,
		twiml=?, url=?, status_callback=?, status_callback_method=?, stream_url=?, error=?, metadata=?,
		record=?, updated_at=?, started_at=?, answered_at=?, ended_at=?, duration=? WHERE sid=?`,
		c.ParentSID, c.From, c.To, c.Direction, c.Status,
		c.TwiML, c.URL, c.StatusCallback, c.StatusCallbackMethod, c.StreamURL, c.Error,
		string(meta), boolInt(c.Record), c.UpdatedAt.Unix(),
		nullableUnix(c.StartedAt), nullableUnix(c.AnsweredAt), nullableUnix(c.EndedAt),
		c.Duration, c.SID)
	return err
}

func (s *Store) GetCall(sid string) (*Call, error) {
	row := s.db.QueryRow(`SELECT `+callColumns+` FROM calls WHERE sid=?`, sid)
	return scanCall(row)
}

func (s *Store) ListCalls(accountSID string, limit, offset int, filters map[string]string) ([]Call, error) {
	if limit <= 0 || limit > 1000 {
		limit = 50
	}
	where, args := callWhere(accountSID, filters)
	args = append(args, limit, offset)
	rows, err := s.db.Query(`SELECT `+callColumns+` FROM calls WHERE `+where+
		` ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Call
	for rows.Next() {
		c, err := scanCall(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *Store) CountCalls(accountSID string, filters map[string]string) (int, error) {
	where, args := callWhere(accountSID, filters)
	var total int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM calls WHERE `+where, args...).Scan(&total)
	return total, err
}

func callWhere(accountSID string, filters map[string]string) (string, []any) {
	where := []string{"account_sid=?"}
	args := []any{accountSID}
	for _, key := range []string{"status", "to", "from", "direction", "parent_sid"} {
		if v := filters[key]; v != "" {
			col := key
			if key == "to" {
				col = "to_number"
			} else if key == "from" {
				col = "from_number"
			}
			where = append(where, col+"=?")
			args = append(args, v)
		}
	}
	if q := strings.TrimSpace(filters["q"]); q != "" {
		like := "%" + q + "%"
		where = append(where, "(sid LIKE ? OR from_number LIKE ? OR to_number LIKE ?)")
		args = append(args, like, like, like)
	}
	return strings.Join(where, " AND "), args
}

func (s *Store) ActiveCalls(accountSID string) ([]Call, error) {
	rows, err := s.db.Query(`SELECT `+callColumns+` FROM calls WHERE account_sid=? AND status IN
		('queued','initiated','ringing','in-progress') ORDER BY created_at DESC`, accountSID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Call
	for rows.Next() {
		c, err := scanCall(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func scanCall(row rowScanner) (*Call, error) {
	var c Call
	var meta string
	var record int
	var created, updated int64
	var started, answered, ended sql.NullInt64
	if err := row.Scan(&c.ID, &c.SID, &c.AccountSID, &c.ParentSID, &c.From, &c.To, &c.Direction, &c.Status,
		&c.TwiML, &c.URL, &c.StatusCallback, &c.StatusCallbackMethod, &c.StreamURL, &c.Error, &meta,
		&record, &created, &updated, &started, &answered, &ended, &c.Duration); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	c.Record = record != 0
	c.CreatedAt = fromUnix(created)
	c.UpdatedAt = fromUnix(updated)
	c.StartedAt = scanNullTime(started)
	c.AnsweredAt = scanNullTime(answered)
	c.EndedAt = scanNullTime(ended)
	_ = json.Unmarshal([]byte(meta), &c.Metadata)
	if c.Metadata == nil {
		c.Metadata = map[string]any{}
	}
	return &c, nil
}

func (s *Store) AddEvent(kind, callSID string, data any) {
	payload, _ := json.Marshal(data)
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	_, _ = s.db.Exec(`INSERT INTO events(ts,kind,call_sid,data) VALUES(?,?,?,?)`,
		now(), kind, callSID, string(payload))
}

type Event struct {
	ID      int64
	Time    time.Time
	Kind    string
	CallSID string
	Data    map[string]any
}

func (s *Store) ListEvents(limit int) ([]Event, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT id,ts,kind,call_sid,data FROM events ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var ts int64
		var data string
		if err := rows.Scan(&e.ID, &ts, &e.Kind, &e.CallSID, &data); err != nil {
			return nil, err
		}
		e.Time = fromUnix(ts)
		_ = json.Unmarshal([]byte(data), &e.Data)
		out = append(out, e)
	}
	return out, rows.Err()
}

/* --------------------------- recordings ----------------------------- */

func (s *Store) AddRecording(r *Recording) error {
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	res, err := s.db.Exec(`INSERT INTO recordings(sid,call_sid,account_sid,path,duration,created_at)
		VALUES(?,?,?,?,?,?)`, r.SID, r.CallSID, r.AccountSID, r.Path, r.Duration, r.CreatedAt.Unix())
	if err != nil {
		return err
	}
	r.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) ListRecordings(callSID string) ([]Recording, error) {
	rows, err := s.db.Query(`SELECT id,sid,call_sid,account_sid,path,duration,created_at
		FROM recordings WHERE call_sid=? ORDER BY id`, callSID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Recording
	for rows.Next() {
		var r Recording
		var created int64
		if err := rows.Scan(&r.ID, &r.SID, &r.CallSID, &r.AccountSID, &r.Path, &r.Duration, &created); err != nil {
			return nil, err
		}
		r.CreatedAt = fromUnix(created)
		out = append(out, r)
	}
	return out, rows.Err()
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
