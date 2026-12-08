/*
 * jio-sip.cpp - JioFiber SIP B2BUA (Linux only)
 *
 * Registers to the JioFiber router's JUICE server over SIP/TLS, listens for a
 * local softphone on UDP 5061, and bridges calls both ways with pjsip.
 * AMR-NB / AMR-WB / PCMU / PCMA are supported through the pjsip conference
 * bridge. Credentials are supplied by the Vani backend through jio-sipd.
 */

#include <unistd.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <netinet/in.h>
#include <arpa/inet.h>
#include <fcntl.h>

#include <iostream>
#include <fstream>
#include <map>
#include <string>
#include <string_view>
#include <vector>
#include <algorithm>
#include <sstream>
#include <cctype>
#include <csignal>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <ctime>
#include <atomic>

extern "C" {
#include <pjsua-lib/pjsua.h>
#include <openssl/evp.h>
}

#define THIS_FILE       "engine.cpp"
#define MAX_CALLS       4

static pjsua_acc_id g_loc_acc_id = PJSUA_INVALID_ID;
static pjsua_acc_id g_up_acc_id  = PJSUA_INVALID_ID;
static pjsua_transport_id g_udp_tid = PJSUA_INVALID_ID;
static pjsua_transport_id g_tls_tid = PJSUA_INVALID_ID;
static std::atomic<bool> g_running{true};
static bool g_403_notified = false;
static std::string g_up_instance_quoted;
static std::string g_loaded_env_path;
static std::string g_explicit_env_path;

/* Optional local softphone auth. Empty LOCAL_USER disables it. */
static std::string g_local_user;
static std::string g_local_pass;
static std::string g_local_realm = "jio-sip";
static std::string g_local_nonce;
static std::string g_local_contact_ip;

/* Source addresses that completed a REGISTER, keyed by IP with an expiry.
 * This lets the internal media server (127.0.0.1), LAN softphones and
 * Tailscale softphones coexist without a single "last registered" gate. */
static std::map<std::string, std::time_t> g_local_sources;

/* Peer call mapping */
static pjsua_call_id g_peer_map[MAX_CALLS];
static pj_bool_t g_bleg[MAX_CALLS];   /* TRUE for the outbound (B) leg */

/* ------------------------------------------------------------------ */
/* String & Environment Helpers                                       */
/* ------------------------------------------------------------------ */

static void signal_handler(int sig) {
    (void)sig;
    g_running = false;
}

static std::string trim(std::string_view s) {
    auto first = s.find_first_not_of(" \t\n\r");
    if (first == std::string_view::npos) return "";
    auto last = s.find_last_not_of(" \t\n\r");
    return std::string(s.substr(first, (last - first + 1)));
}

static std::string sanitize_sip_uri(std::string_view raw) {
    std::string s = trim(raw);
    while (!s.empty() && (s.front() == '<' || s.front() == '"' || s.front() == '\'')) s.erase(0, 1);
    while (!s.empty() && (s.back() == '>' || s.back() == '"' || s.back() == '\'')) s.pop_back();
    return trim(s);
}

/* Jio's JUICE leg expects the STD "0" prefix on off-net Indian mobiles:
 *   10-digit mobile      -> 0 + 10 digits
 *   +91 + 10-digit       -> 0 + 10 digits
 *   already 0-prefixed   -> unchanged
 *   other international  -> leading + removed
 */
static std::string normalize_jio_number(std::string_view raw) {
    std::string n;
    n.reserve(raw.size());
    for (char c : raw) {
        if (std::isdigit((unsigned char)c) || c == '+') n.push_back(c);
    }

    if (n.rfind("+91", 0) == 0 && n.size() == 13) {
        return "0" + n.substr(3);
    }
    if (n.size() == 10 && n[0] >= '6' && n[0] <= '9') {
        return "0" + n;
    }
    if (!n.empty() && n[0] == '+') {
        n.erase(0, 1);
    }
    return n;
}

/* Pull the user part out of a SIP URI / From value. */
static std::string extract_sip_user(std::string_view raw) {
    std::string s = trim(raw);
    auto sip_pos = s.find("sip:");
    if (sip_pos == std::string::npos) sip_pos = s.find("sips:");
    if (sip_pos != std::string::npos) {
        auto colon = s.find(':', sip_pos);
        if (colon != std::string::npos) s = s.substr(colon + 1);
    }
    auto at = s.find('@');
    if (at != std::string::npos) s = s.substr(0, at);
    auto gt = s.find('>');
    if (gt != std::string::npos) s = s.substr(0, gt);
    return trim(s);
}

/* ------------------------------------------------------------------ */
/* Optional local softphone digest auth                               */
/* ------------------------------------------------------------------ */

static std::string pj_to_string(const pj_str_t &s) {
    return s.ptr ? std::string(s.ptr, static_cast<std::size_t>(s.slen)) : std::string();
}

static std::string md5_hex(std::string_view input) {
    unsigned char digest[EVP_MAX_MD_SIZE];
    unsigned int digest_len = 0;
    EVP_MD_CTX *ctx = EVP_MD_CTX_new();
    if (!ctx) return {};
    EVP_DigestInit_ex(ctx, EVP_md5(), nullptr);
    EVP_DigestUpdate(ctx, input.data(), input.size());
    EVP_DigestFinal_ex(ctx, digest, &digest_len);
    EVP_MD_CTX_free(ctx);

    static const char hex[] = "0123456789abcdef";
    std::string out;
    out.reserve(digest_len * 2);
    for (unsigned int i = 0; i < digest_len; ++i) {
        out.push_back(hex[digest[i] >> 4]);
        out.push_back(hex[digest[i] & 0x0f]);
    }
    return out;
}

static bool iequals(std::string_view a, std::string_view b) {
    if (a.size() != b.size()) return false;
    for (std::size_t i = 0; i < a.size(); ++i) {
        if (std::tolower((unsigned char)a[i]) != std::tolower((unsigned char)b[i])) return false;
    }
    return true;
}

static bool local_auth_required() {
    return !g_local_user.empty() && !g_local_pass.empty();
}

static bool verify_local_digest(pjsip_rx_data *rdata) {
    if (!local_auth_required()) return true;

    pjsip_msg *msg = rdata->msg_info.msg;
    auto *auth = (pjsip_authorization_hdr *)pjsip_msg_find_hdr(msg, PJSIP_H_AUTHORIZATION, nullptr);
    if (!auth) {
        auth = (pjsip_authorization_hdr *)pjsip_msg_find_hdr(msg, PJSIP_H_PROXY_AUTHORIZATION, nullptr);
    }
    if (!auth) return false;

    const auto &d = auth->credential.digest;
    if (!iequals(pj_to_string(auth->scheme), "digest")) return false;
    if (pj_to_string(d.username) != g_local_user) return false;
    if (pj_to_string(d.realm) != g_local_realm) return false;
    if (pj_to_string(d.nonce) != g_local_nonce) return false;

    const std::string uri = pj_to_string(d.uri);
    const std::string method = pj_to_string(msg->line.req.method.name);
    const std::string ha1 = md5_hex(g_local_user + ":" + g_local_realm + ":" + g_local_pass);
    const std::string ha2 = md5_hex(method + ":" + uri);
    const std::string qop = pj_to_string(d.qop);

    std::string expected;
    if (!qop.empty()) {
        expected = md5_hex(ha1 + ":" + pj_to_string(d.nonce) + ":" +
                           pj_to_string(d.nc) + ":" + pj_to_string(d.cnonce) + ":" +
                           qop + ":" + ha2);
    } else {
        expected = md5_hex(ha1 + ":" + pj_to_string(d.nonce) + ":" + ha2);
    }
    return iequals(expected, pj_to_string(d.response));
}

static void send_auth_challenge(pjsip_rx_data *rdata) {
    pjsip_tx_data *tdata = nullptr;
    if (pjsip_endpt_create_response(pjsua_get_pjsip_endpt(), rdata, 401, nullptr, &tdata) != PJ_SUCCESS || !tdata) {
        return;
    }

    auto *hdr = pjsip_www_authenticate_hdr_create(tdata->pool);
    hdr->scheme = pj_str((char *)"Digest");
    hdr->challenge.digest.realm = pj_str((char *)g_local_realm.c_str());
    hdr->challenge.digest.nonce = pj_str((char *)g_local_nonce.c_str());
    hdr->challenge.digest.algorithm = pj_str((char *)"MD5");
    hdr->challenge.digest.qop = pj_str((char *)"auth");
    pjsip_msg_add_hdr(tdata->msg, (pjsip_hdr *)hdr);

    pjsip_endpt_send_response2(pjsua_get_pjsip_endpt(), rdata, tdata, nullptr, nullptr);
}

static void load_env_file(const std::string &filename) {
    std::vector<std::string> candidates;
    if (!g_explicit_env_path.empty()) {
        candidates.push_back(g_explicit_env_path);
    } else {
        const char *env_override = getenv("B2BUA_ENV_FILE");
        if (env_override && *env_override) {
            candidates.push_back(env_override);
        } else {
            candidates.push_back(filename);
            const char *home = getenv("HOME");
            if (home && *home) {
                candidates.push_back(std::string(home) + "/.jio_b2bua.env");
            }
            candidates.push_back("/etc/jio_b2bua.env");
        }
    }

    std::ifstream file;
    std::string opened_path;
    for (const auto &cand : candidates) {
        file.open(cand);
        if (file.is_open()) {
            opened_path = cand;
            break;
        }
        file.clear();
    }
    if (!file.is_open()) return;

    g_loaded_env_path = opened_path;
    std::string line;
    while (std::getline(file, line)) {
        line = trim(line);
        if (line.empty() || line[0] == '#') continue;
        auto eq = line.find('=');
        if (eq != std::string::npos) {
            std::string key = trim(line.substr(0, eq));
            std::string val = trim(line.substr(eq + 1));
            if (!val.empty() && (val.front() == '"' || val.front() == '\'')) val.erase(0, 1);
            if (!val.empty() && (val.back() == '"' || val.back() == '\'')) val.pop_back();
            setenv(key.c_str(), val.c_str(), 1);
        }
    }
    std::cout << "[jio-sip] Loaded configuration from " << opened_path << std::endl;
}

static std::string get_env_def(const char *name, const char *def_val) {
    const char *v = getenv(name);
    return (v && *v) ? std::string(v) : std::string(def_val);
}

static bool is_env_valid() {
    const char *pub = getenv("PUBLIC_ID");
    const char *pass = getenv("SIP_PASSWORD");
    if (!pass || !*pass) pass = getenv("AUTH_PASS");
    return (pub && *pub && pass && *pass);
}

static void notify_reauth_required(const char *detail) {
    std::cerr << "[jio-sip] " << detail
              << " Re-authenticate the Jio bridge from the Vani dashboard."
              << std::endl;
}

static std::string g_registered_softphone_contact;
static std::string g_external_softphone_contact;
static std::time_t g_external_softphone_expires = 0;

static bool get_local_ip_for_dst(const pj_sockaddr *dst, char *ip_buf, int ip_buf_len);

static bool local_source_allowed(const std::string &source) {
    auto it = g_local_sources.find(source);
    if (it == g_local_sources.end()) return false;
    if (it->second <= std::time(nullptr)) {
        g_local_sources.erase(it);
        return false;
    }
    return true;
}

static bool source_is_loopback(const char *source) {
    if (!source || !*source) return false;
    const std::string value(source);
    return value == "127.0.0.1" || value == "::1" || value == "localhost";
}

static pj_bool_t on_rx_request_reg(pjsip_rx_data *rdata) {
    pjsip_msg *msg = rdata->msg_info.msg;
    int method = msg->line.req.method.id;

    /* Handle softphone CANCEL requests to prevent SIP routing loops over VPN/Tailscale */
    if (method == PJSIP_CANCEL_METHOD || pj_strcmp2(&msg->line.req.method.name, "CANCEL") == 0) {
        PJ_LOG(3, (THIS_FILE, "[jio-sip] Received softphone CANCEL over transport, returning 200 OK"));
        pjsip_tx_data *tdata = nullptr;
        if (pjsip_endpt_create_response(pjsua_get_pjsip_endpt(), rdata, 200, NULL, &tdata) == PJ_SUCCESS && tdata) {
            pjsip_endpt_send_response2(pjsua_get_pjsip_endpt(), rdata, tdata, NULL, NULL);
        }
        return PJ_FALSE; /* Allow PJSIP to process CANCEL natively on the target call transaction */
    }

    /* Handle softphone REGISTER, SUBSCRIBE, PUBLISH, and OPTIONS */
    if (method == PJSIP_REGISTER_METHOD || 
        pj_strcmp2(&msg->line.req.method.name, "SUBSCRIBE") == 0 || 
        pj_strcmp2(&msg->line.req.method.name, "OPTIONS") == 0 ||
        pj_strcmp2(&msg->line.req.method.name, "PUBLISH") == 0) {
        
        /* Enforce the optional shared local credential on REGISTER. */
        if (method == PJSIP_REGISTER_METHOD && local_auth_required() && !verify_local_digest(rdata)) {
            PJ_LOG(3, (THIS_FILE, "[jio-sip] softphone REGISTER requires authentication"));
            send_auth_challenge(rdata);
            return PJ_TRUE;
        }

        /* Save registered softphone contact for incoming call routing */
        std::string registered_contact;
        if (method == PJSIP_REGISTER_METHOD) {
            if (rdata->pkt_info.src_name[0] != '\0') {
                g_local_contact_ip = rdata->pkt_info.src_name;
            }
            pjsip_contact_hdr *c_hdr = (pjsip_contact_hdr*) pjsip_msg_find_hdr(rdata->msg_info.msg, PJSIP_H_CONTACT, NULL);
            if (c_hdr && c_hdr->uri) {
                char uri_buf[256];
                int uri_len = pjsip_uri_print(PJSIP_URI_IN_CONTACT_HDR, c_hdr->uri, uri_buf, sizeof(uri_buf) - 1);
                if (uri_len > 0) {
                    uri_buf[uri_len] = '\0';
                    registered_contact = sanitize_sip_uri(uri_buf);
                    g_registered_softphone_contact = registered_contact;
                    PJ_LOG(3, (THIS_FILE, "[jio-sip] Softphone registered contact: %s", g_registered_softphone_contact.c_str()));
                }
            } else if (rdata->pkt_info.src_name[0] != '\0') {
                char src_buf[128];
                pj_ansi_snprintf(src_buf, sizeof(src_buf), "sip:100@%s:%d", rdata->pkt_info.src_name, rdata->pkt_info.src_port);
                registered_contact = src_buf;
                g_registered_softphone_contact = registered_contact;
                PJ_LOG(3, (THIS_FILE, "[jio-sip] Softphone registered from src: %s", g_registered_softphone_contact.c_str()));
            }
        }
        
        pjsip_tx_data *tdata = nullptr;
        pjsip_contact_hdr *req_contact = nullptr;
        pjsip_contact_hdr *res_contact = nullptr;
        pjsip_expires_hdr *req_exp = nullptr;
        pjsip_expires_hdr *res_exp = nullptr;
        pjsip_to_hdr *to_hdr = nullptr;

        pj_status_t status = pjsip_endpt_create_response(pjsua_get_pjsip_endpt(), rdata, 200, NULL, &tdata);
        if (status == PJ_SUCCESS && tdata) {
            /* For REGISTER 200 OK, remove bogus To tag generated by pjsip_endpt_create_response if request had no To tag */
            if (method == PJSIP_REGISTER_METHOD) {
                pjsip_to_hdr *req_to = (pjsip_to_hdr*) pjsip_msg_find_hdr(rdata->msg_info.msg, PJSIP_H_TO, NULL);
                to_hdr = (pjsip_to_hdr*) pjsip_msg_find_hdr(tdata->msg, PJSIP_H_TO, NULL);
                if (to_hdr && req_to && req_to->tag.slen == 0) {
                    to_hdr->tag.slen = 0;
                }
            }

            /* Extract requested expires value from request (Expires header or Contact expires param) */
            pj_int32_t expires_val = 3600;
            req_exp = (pjsip_expires_hdr*) pjsip_msg_find_hdr(rdata->msg_info.msg, PJSIP_H_EXPIRES, NULL);
            if (req_exp) {
                expires_val = req_exp->ivalue;
            } else {
                req_contact = (pjsip_contact_hdr*) pjsip_msg_find_hdr(rdata->msg_info.msg, PJSIP_H_CONTACT, NULL);
                if (req_contact && req_contact->expires != PJSIP_EXPIRES_NOT_SPECIFIED) {
                    expires_val = (pj_int32_t)req_contact->expires;
                }
            }
            if (method == PJSIP_REGISTER_METHOD && rdata->pkt_info.src_name[0] != '\0') {
                if (expires_val > 0) {
                    g_local_sources[rdata->pkt_info.src_name] =
                        std::time(nullptr) + expires_val;
                    if (!source_is_loopback(rdata->pkt_info.src_name) && !registered_contact.empty()) {
                        g_external_softphone_contact = registered_contact;
                        g_external_softphone_expires = std::time(nullptr) + expires_val;
                        PJ_LOG(3, (THIS_FILE, "[jio-sip] External softphone contact: %s",
                                   g_external_softphone_contact.c_str()));
                    }
                } else {
                    g_local_sources.erase(rdata->pkt_info.src_name);
                    g_registered_softphone_contact.clear();
                    g_local_contact_ip.clear();
                    if (!source_is_loopback(rdata->pkt_info.src_name)) {
                        g_external_softphone_contact.clear();
                        g_external_softphone_expires = 0;
                    }
                }
            }

            PJ_LOG(3, (THIS_FILE, "[jio-sip] Received softphone %.*s (expires=%d), returning RFC 3261 compliant 200 OK",
                   (int)msg->line.req.method.name.slen, msg->line.req.method.name.ptr, expires_val));

            req_contact = (pjsip_contact_hdr*) pjsip_msg_find_hdr(rdata->msg_info.msg, PJSIP_H_CONTACT, NULL);
            if (req_contact) {
                res_contact = (pjsip_contact_hdr*) pjsip_hdr_clone(tdata->pool, req_contact);
                if (res_contact) {
                    res_contact->expires = expires_val;
                    pjsip_msg_add_hdr(tdata->msg, (pjsip_hdr*)res_contact);
                }
            }

            res_exp = pjsip_expires_hdr_create(tdata->pool, expires_val);
            if (res_exp) {
                pjsip_msg_add_hdr(tdata->msg, (pjsip_hdr*)res_exp);
            }

            pjsip_endpt_send_response2(pjsua_get_pjsip_endpt(), rdata, tdata, NULL, NULL);
            return PJ_TRUE;
        }
    }
    return PJ_FALSE;
}

/* Get the local IP that the OS would use to route to the given destination.
 * Uses the UDP connect trick (no packets sent): connect a temp UDP socket to
 * dst, then getsockname() to read which local IP was chosen by the kernel. */
static bool get_local_ip_for_dst(const pj_sockaddr *dst, char *ip_buf, int ip_buf_len) {
    pj_sock_t s = PJ_INVALID_SOCKET;
    if (pj_sock_socket(pj_AF_INET(), pj_SOCK_DGRAM(), 0, &s) != PJ_SUCCESS) return false;
    bool ok = false;
    if (pj_sock_connect(s, dst, (int)pj_sockaddr_get_len(dst)) == PJ_SUCCESS) {
        pj_sockaddr local_addr;
        int addr_len = (int)sizeof(local_addr);
        pj_bzero(&local_addr, sizeof(local_addr));
        if (pj_sock_getsockname(s, &local_addr, &addr_len) == PJ_SUCCESS) {
            if (pj_sockaddr_print(&local_addr, ip_buf, ip_buf_len, 0) != NULL) {
                ok = (strcmp(ip_buf, "0.0.0.0") != 0 && ip_buf[0] != '\0');
            }
        }
    }
    pj_sock_close(s);
    return ok;
}


static std::string json_escape(const std::string &value) {
    std::string out;
    out.reserve(value.size() + 8);
    for (char c : value) {
        if (c == '"' || c == '\\') out.push_back('\\');
        out.push_back(c);
    }
    return out;
}

/* Ask the control plane whether this call should ring the softphone directly
 * or go through the TwiML/media server. Only loopback HTTP is used. */
static bool query_softphone_route(const std::string &from, const std::string &to,
                                  bool &softphone) {
    softphone = false;
    std::string url = get_env_def("VANI_ROUTE_URL", "http://127.0.0.1:8080/api/internal/route");
    if (url.rfind("http://", 0) != 0) return false;
    std::string rest = url.substr(7);
    auto slash = rest.find('/');
    std::string host_port = rest.substr(0, slash);
    std::string path = (slash == std::string::npos) ? "/" : rest.substr(slash);
    std::string host = host_port;
    int port = 80;
    auto colon = host_port.rfind(':');
    if (colon != std::string::npos) {
        host = host_port.substr(0, colon);
        port = std::atoi(host_port.c_str() + colon + 1);
    }
    if (host.empty() || port <= 0 || port > 65535) return false;

    int fd = ::socket(AF_INET, SOCK_STREAM, 0);
    if (fd < 0) return false;
    struct timeval tv {};
    tv.tv_sec = 1;
    tv.tv_usec = 0;
    ::setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    ::setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &tv, sizeof(tv));

    struct sockaddr_in addr {};
    addr.sin_family = AF_INET;
    addr.sin_port = htons(static_cast<uint16_t>(port));
    if (::inet_pton(AF_INET, host.c_str(), &addr.sin_addr) != 1 ||
        ::connect(fd, reinterpret_cast<struct sockaddr *>(&addr), sizeof(addr)) != 0) {
        ::close(fd);
        return false;
    }

    std::string body = "{\"from\":\"" + json_escape(from) + "\",\"to\":\"" +
                       json_escape(to) + "\"}";
    std::ostringstream request;
    request << "POST " << path << " HTTP/1.1\r\n"
            << "Host: " << host_port << "\r\n"
            << "Content-Type: application/json\r\n"
            << "Content-Length: " << body.size() << "\r\n"
            << "Connection: close\r\n\r\n"
            << body;
    std::string raw = request.str();
    size_t sent = 0;
    while (sent < raw.size()) {
        ssize_t n = ::send(fd, raw.data() + sent, raw.size() - sent, 0);
        if (n <= 0) {
            ::close(fd);
            return false;
        }
        sent += static_cast<size_t>(n);
    }

    std::string response;
    char buf[4096];
    for (int i = 0; i < 16 && response.size() < 16384; ++i) {
        ssize_t n = ::recv(fd, buf, sizeof(buf), 0);
        if (n <= 0) break;
        response.append(buf, static_cast<size_t>(n));
    }
    ::close(fd);

    if (response.find("200 OK") == std::string::npos) return false;
    softphone = response.find("\"action\":\"softphone\"") != std::string::npos;
    return true;
}

static bool parse_uri_host(const pj_str_t &uri, std::string &host) {
    if (!uri.ptr || uri.slen <= 0) return false;
    std::string value(uri.ptr, (size_t)uri.slen);
    auto at = value.find('@');
    if (at == std::string::npos) return false;
    std::string host_port = value.substr(at + 1);
    auto semi = host_port.find(';');
    if (semi != std::string::npos) host_port.resize(semi);
    auto gt = host_port.find('>');
    if (gt != std::string::npos) host_port.resize(gt);
    host_port = trim(host_port);
    if (host_port.empty()) return false;
    if (host_port.front() == '[') {
        auto end = host_port.find(']');
        if (end == std::string::npos) return false;
        host = host_port.substr(1, end - 1);
    } else {
        auto colon = host_port.rfind(':');
        if (colon != std::string::npos) host_port.resize(colon);
        host = host_port;
    }
    return !host.empty();
}

/* pjsua calls this after creating the local SDP and before sending it. This is
 * the earliest point where the body exists, so use it to advertise the local
 * address that actually routes to the softphone. */
static void on_call_sdp_created(pjsua_call_id call_id,
                                pjmedia_sdp_session *sdp,
                                pj_pool_t *pool,
                                const pjmedia_sdp_session *rem_sdp) {
    PJ_UNUSED_ARG(rem_sdp);
    if (!sdp || !pool) return;

    pjsua_call_info ci;
    if (pjsua_call_get_info(call_id, &ci) != PJ_SUCCESS) return;

    /* Only the local softphone leg needs per-client address rewriting. Jio is
     * reached over the upstream TLS account and keeps its own LAN address. */
    if (ci.acc_id != g_loc_acc_id) return;

    std::string host;
    if (!parse_uri_host(ci.remote_contact, host) &&
        !parse_uri_host(ci.remote_info, host)) {
        pj_str_t fallback = pj_str((char*)g_registered_softphone_contact.c_str());
        if (!parse_uri_host(fallback, host)) return;
    }

    pj_str_t host_str = pj_str((char*)host.c_str());
    pj_sockaddr dst;
    pj_bzero(&dst, sizeof(dst));
    if (pj_sockaddr_init(pj_AF_INET(), &dst, &host_str, 5060) != PJ_SUCCESS) {
        return;
    }

    char ip_buf[PJ_INET6_ADDRSTRLEN];
    if (!get_local_ip_for_dst(&dst, ip_buf, sizeof(ip_buf))) return;

    pj_strdup2(pool, &sdp->origin.addr, ip_buf);
    if (sdp->conn) {
        pj_strdup2(pool, &sdp->conn->addr, ip_buf);
    }
    for (unsigned mi = 0; mi < sdp->media_count; ++mi) {
        pjmedia_sdp_media *media = sdp->media[mi];
        if (!media) continue;
        if (media->conn) {
            pj_strdup2(pool, &media->conn->addr, ip_buf);
        }
        pjmedia_sdp_attr *rtcp = pjmedia_sdp_media_find_attr2(media, "rtcp", NULL);
        if (rtcp && rtcp->value.slen > 0) {
            std::string value(rtcp->value.ptr, (size_t)rtcp->value.slen);
            auto pos = value.find("IN IP4 ");
            if (pos != std::string::npos) {
                value = value.substr(0, pos + 7) + ip_buf;
                pj_strdup2(pool, &rtcp->value, value.c_str());
            }
        }
    }

    PJ_LOG(3, (THIS_FILE, "[sdp-fix] call %d advertises %s to %s",
               call_id, ip_buf, host.c_str()));
}

static pj_status_t on_tx_msg_fix_contact(pjsip_tx_data *tdata) {
    if (!tdata || !tdata->msg) return PJ_SUCCESS;
    if (!tdata->tp_info.transport) return PJ_SUCCESS;

    /* Upstream TLS: Jio ONT (JCOW404/JUICEJFV) requires +sip.instance on INVITE Contact headers */
    if (tdata->tp_info.transport->key.type == PJSIP_TRANSPORT_TLS) {
        if (!g_up_instance_quoted.empty()) {
            pjsip_contact_hdr *contact = (pjsip_contact_hdr*) pjsip_msg_find_hdr(tdata->msg, PJSIP_H_CONTACT, NULL);
            if (contact && !contact->star) {
                pj_str_t inst_name = pj_str((char*)"+sip.instance");
                if (!pjsip_param_find(&contact->other_param, &inst_name)) {
                    pjsip_param *prm = PJ_POOL_ALLOC_T(tdata->pool, pjsip_param);
                    if (prm) {
                        pj_strdup2(tdata->pool, &prm->name, "+sip.instance");
                        pj_strdup2(tdata->pool, &prm->value, g_up_instance_quoted.c_str());
                        pj_list_insert_before(&contact->other_param, prm);
                    }
                }
            }
        }
        return PJ_SUCCESS;
    }

    /* Only rewrite host/port/SDP on the LOCAL UDP softphone transport */
    if (tdata->tp_info.transport->key.type != PJSIP_TRANSPORT_UDP) return PJ_SUCCESS;

    /* Pick the local interface per destination, not globally. This is what
     * lets the internal media server (127.0.0.1), LAN softphones and
     * Tailscale/other VPN softphones coexist with correct SDP and Contact. */
    char ip_str[PJ_INET6_ADDRSTRLEN];
    bool have_local_ip = false;

    pj_sockaddr dst = tdata->tp_info.dst_addr;
    if (dst.addr.sa_family != pj_AF_INET() &&
        tdata->tp_info.transport->remote_name.host.slen > 0) {
        pj_sockaddr_init(pj_AF_INET(), &dst,
                         &tdata->tp_info.transport->remote_name.host,
                         tdata->tp_info.transport->remote_name.port);
    }
    if (dst.addr.sa_family == pj_AF_INET()) {
        have_local_ip = get_local_ip_for_dst(&dst, ip_str, sizeof(ip_str));
    }
    if (!have_local_ip) return PJ_SUCCESS; /* can't determine, leave as is */

    pj_str_t local_host = pj_str(ip_str);
    /* Pool-dup so ptr stays valid after this function returns */
    local_host = pj_str((char*)pj_pool_alloc(tdata->pool, local_host.slen + 1));
    pj_memcpy(local_host.ptr, ip_str, strlen(ip_str) + 1);
    local_host.slen = (pj_ssize_t)strlen(ip_str);

    pj_uint16_t local_port = (pj_uint16_t)tdata->tp_info.transport->local_name.port;

    /* 1. Rewrite Contact header host and port */
    pjsip_contact_hdr *contact = (pjsip_contact_hdr*) pjsip_msg_find_hdr(tdata->msg, PJSIP_H_CONTACT, NULL);
    if (contact && contact->uri && PJSIP_URI_SCHEME_IS_SIP(contact->uri)) {
        pjsip_sip_uri *sip_uri = (pjsip_sip_uri*) pjsip_uri_get_uri(contact->uri);
        if (sip_uri) {
            sip_uri->host = local_host;
            if (local_port > 0) sip_uri->port = local_port;
        }
    }

    /* 2. Rewrite SDP c=IN IP4 / o= if body is application/sdp */
    if (tdata->msg->body && tdata->msg->body->len > 0 &&
        pj_stricmp2(&tdata->msg->body->content_type.type,    "application") == 0 &&
        pj_stricmp2(&tdata->msg->body->content_type.subtype, "sdp") == 0) {

        pjmedia_sdp_session *sdp_sess = NULL;
        if (pjmedia_sdp_parse(tdata->pool,
                              (char*)tdata->msg->body->data,
                              tdata->msg->body->len,
                              &sdp_sess) == PJ_SUCCESS && sdp_sess) {
            sdp_sess->origin.addr = local_host;
            if (sdp_sess->conn) {
                sdp_sess->conn->addr = local_host;
            }
            for (unsigned mi = 0; mi < sdp_sess->media_count; ++mi) {
                if (sdp_sess->media[mi]->conn) {
                    sdp_sess->media[mi]->conn->addr = local_host;
                }
            }
            {
                char sdp_buf[8192];
                int sdp_len = pjmedia_sdp_print(sdp_sess, sdp_buf, sizeof(sdp_buf));
                if (sdp_len > 0 && (size_t)sdp_len < sizeof(sdp_buf)) {
                    char *new_data = (char*)pj_pool_alloc(tdata->pool, sdp_len + 1);
                    if (new_data) {
                        pj_memcpy(new_data, sdp_buf, sdp_len);
                        new_data[sdp_len] = '\0';
                        tdata->msg->body->data = new_data;
                        tdata->msg->body->len  = sdp_len;
                        PJ_LOG(3, (THIS_FILE, "SDP rewritten to local address %s", ip_str));
                    }
                }
            }
        }
    }

    return PJ_SUCCESS;
}

static pjsip_module mod_b2bua_reg = {
    NULL, NULL,
    { (char*)"mod-b2bua-reg", 13 },
    -1,
    PJSIP_MOD_PRIORITY_APPLICATION,
    NULL, NULL, NULL, NULL,
    &on_rx_request_reg,
    NULL,
    &on_tx_msg_fix_contact,
    &on_tx_msg_fix_contact,
    NULL
};

/* ------------------------------------------------------------------ */
/* Media bridging                                                     */
/* ------------------------------------------------------------------ */

static void try_bridge(pjsua_call_id call_id) {
    if (call_id < 0 || call_id >= MAX_CALLS) return;

    pjsua_call_id peer = g_peer_map[call_id];
    if (peer == PJSUA_INVALID_ID) return;

    pjsua_call_info ci, peer_ci;
    if (pjsua_call_get_info(call_id, &ci) != PJ_SUCCESS) return;
    if (pjsua_call_get_info(peer, &peer_ci) != PJ_SUCCESS) return;

    if (ci.media_cnt > 0 && peer_ci.media_cnt > 0 &&
        ci.media[0].type == PJMEDIA_TYPE_AUDIO &&
        peer_ci.media[0].type == PJMEDIA_TYPE_AUDIO &&
        ci.media[0].status == PJSUA_CALL_MEDIA_ACTIVE &&
        peer_ci.media[0].status == PJSUA_CALL_MEDIA_ACTIVE) {

        pjsua_conf_port_id slot_a = ci.media[0].stream.aud.conf_slot;
        pjsua_conf_port_id slot_b = peer_ci.media[0].stream.aud.conf_slot;

        if (slot_a != PJSUA_INVALID_ID && slot_b != PJSUA_INVALID_ID && slot_a != slot_b) {
            /* Disconnect both call legs from local sound/null device (slot 0) to avoid mixing noise/drift */
            pjsua_conf_disconnect(0, slot_a);
            pjsua_conf_disconnect(slot_a, 0);
            pjsua_conf_disconnect(0, slot_b);
            pjsua_conf_disconnect(slot_b, 0);

            bool ab = false;
            bool ba = false;
            pjsua_conf_port_info info_a, info_b;
            if (pjsua_conf_get_port_info(slot_a, &info_a) == PJ_SUCCESS) {
                for (unsigned i = 0; i < info_a.listener_cnt; ++i) {
                    if (info_a.listeners[i] == slot_b) { ab = true; break; }
                }
            }
            if (pjsua_conf_get_port_info(slot_b, &info_b) == PJ_SUCCESS) {
                for (unsigned i = 0; i < info_b.listener_cnt; ++i) {
                    if (info_b.listeners[i] == slot_a) { ba = true; break; }
                }
            }

            pj_status_t st_ab = PJ_SUCCESS;
            pj_status_t st_ba = PJ_SUCCESS;
            if (!ab) st_ab = pjsua_conf_connect(slot_a, slot_b);
            if (!ba) st_ba = pjsua_conf_connect(slot_b, slot_a);
            PJ_LOG(3, (THIS_FILE, "Media bridge slots %d<->%d (A->B=%s/%d, B->A=%s/%d)",
                       slot_a, slot_b,
                       ab ? "already" : "connect", st_ab,
                       ba ? "already" : "connect", st_ba));
        }
    }
}

static void dump_call(pjsua_call_id id, const char* when) {
    char buf[3072];
    if (pjsua_call_is_active(id) && pjsua_call_dump(id, PJ_TRUE, buf, sizeof(buf), "  ") == PJ_SUCCESS) {
        PJ_LOG(3, (THIS_FILE, "=== [%s] Call %d RTP Dump ===\n%s", when, id, buf));
    }
}

static void on_dtmf_digit(pjsua_call_id call_id, int digit) {
    PJ_LOG(3, (THIS_FILE, "DTMF received on call %d", call_id));
    if (call_id < 0 || call_id >= MAX_CALLS || digit <= 0 || digit > 255) return;
    pjsua_call_id peer = g_peer_map[call_id];
    if (peer == PJSUA_INVALID_ID) return;

    char text[2] = {(char)digit, '\0'};
    pj_str_t digits = pj_str(text);
    pj_status_t status = pjsua_call_dial_dtmf(peer, &digits);
    PJ_LOG(3, (THIS_FILE, "Forwarding DTMF from call %d to call %d (status=%d)",
               call_id, peer, status));
}

static void on_call_media_state(pjsua_call_id call_id) {
    try_bridge(call_id);
    dump_call(call_id, "media-state");
}

static void on_call_state(pjsua_call_id call_id, pjsip_event *e) {
    pjsua_call_info ci;
    PJ_UNUSED_ARG(e);

    if (call_id < 0 || call_id >= MAX_CALLS) return;

    pjsua_call_get_info(call_id, &ci);
    PJ_LOG(3, (THIS_FILE, "Call %d state = %.*s", call_id, (int)ci.state_text.slen, ci.state_text.ptr));

    if (ci.state == PJSIP_INV_STATE_DISCONNECTED) {
        PJ_LOG(3, (THIS_FILE, "Call %d disconnected (reason=%d %.*s)",
                   call_id, ci.last_status,
                   (int)ci.last_status_text.slen, ci.last_status_text.ptr));

        pjsua_call_id peer = g_peer_map[call_id];
        if (peer != PJSUA_INVALID_ID) {
            const int failcode = (g_bleg[call_id] && ci.last_status >= 300 && ci.last_status < 700)
                                     ? ci.last_status : 0;
            g_peer_map[call_id] = PJSUA_INVALID_ID;
            g_peer_map[peer]    = PJSUA_INVALID_ID;
            g_bleg[call_id] = PJ_FALSE;
            g_bleg[peer]    = PJ_FALSE;

            pjsua_call_info peer_ci;
            if (pjsua_call_get_info(peer, &peer_ci) == PJ_SUCCESS &&
                peer_ci.state < PJSIP_INV_STATE_DISCONNECTED) {
                PJ_LOG(3, (THIS_FILE, "Hanging up peer call %d with %d %.*s (peer_state=%s)",
                           peer, failcode,
                           (int)ci.last_status_text.slen, ci.last_status_text.ptr,
                           peer_ci.state_text.ptr));
                pj_str_t reason = ci.last_status_text;
                pjsua_call_hangup(peer, failcode, failcode ? &reason : NULL, NULL);
            }
        }
    }
    else if (ci.state == PJSIP_INV_STATE_EARLY) {
        pjsua_call_id peer = g_peer_map[call_id];
        if (peer != PJSUA_INVALID_ID) {
            pjsua_call_info peer_ci;
            if (pjsua_call_get_info(peer, &peer_ci) == PJ_SUCCESS &&
                peer_ci.state < PJSIP_INV_STATE_EARLY) {
                int code = (ci.last_status > 0) ? ci.last_status : 180;
                pjsua_call_answer(peer, code, NULL, NULL);
            }
        }
        try_bridge(call_id);
    }
    else if (ci.state == PJSIP_INV_STATE_CONFIRMED) {
        pjsua_call_id peer = g_peer_map[call_id];
        if (peer != PJSUA_INVALID_ID) {
            pjsua_call_info peer_ci;
            if (pjsua_call_get_info(peer, &peer_ci) == PJ_SUCCESS &&
                peer_ci.state < PJSIP_INV_STATE_CONFIRMED) {
                pjsua_call_answer(peer, 200, NULL, NULL);
            }
        }
        try_bridge(call_id);
    }
}

static void on_incoming_call(pjsua_acc_id acc_id, pjsua_call_id call_id,
                             pjsip_rx_data *rdata) {
    pjsua_call_info ci;
    pjsua_call_get_info(call_id, &ci);
    PJ_LOG(3, (THIS_FILE, "Incoming call %d to %.*s from %.*s (acc %d)",
               call_id,
               (int)ci.local_info.slen, ci.local_info.ptr,
               (int)ci.remote_info.slen, ci.remote_info.ptr,
               acc_id));

    std::string incoming_uri(ci.local_info.ptr, (size_t)ci.local_info.slen);
    const bool local_softphone_route =
        acc_id == g_loc_acc_id &&
        (incoming_uri.find("sip:softphone@") != std::string::npos ||
         incoming_uri.find("sips:softphone@") != std::string::npos);
    const bool have_external_softphone =
        !g_external_softphone_contact.empty() &&
        g_external_softphone_expires > std::time(nullptr);

    /* CASE 1: INCOMING CALL FROM JIO IMS -> Ring Local Softphone */
    if (acc_id == g_up_acc_id || local_softphone_route) {
        if (local_softphone_route) {
            PJ_LOG(3, (THIS_FILE, "[jio-sip] Softphone bridge requested by media server"));
            if (!have_external_softphone) {
                PJ_LOG(1, (THIS_FILE, "[jio-sip] No registered softphone for bridge request"));
                pjsua_call_answer(call_id, 480, NULL, NULL);
                return;
            }
        } else {
            PJ_LOG(3, (THIS_FILE, "[jio-sip] Incoming call from Jio IMS - routing to local softphone"));
        }

        std::string caller = extract_sip_user(pj_to_string(ci.remote_info));
        std::string dialed = extract_sip_user(pj_to_string(ci.local_info));
        bool pre_softphone = false;
        bool pre_routed = false;
        if (!local_softphone_route) {
            pre_routed = query_softphone_route(caller, dialed, pre_softphone);
        }

        std::string dest;
        if (local_softphone_route) {
            dest = g_external_softphone_contact;
        } else if (pre_routed) {
            if (pre_softphone) {
                if (!have_external_softphone) {
                    PJ_LOG(1, (THIS_FILE, "[jio-sip] Pre-route selected softphone but none is registered"));
                    pjsua_call_answer(call_id, 480, NULL, NULL);
                    return;
                }
                dest = g_external_softphone_contact;
                PJ_LOG(3, (THIS_FILE, "[jio-sip] Pre-route: ringing softphone"));
            } else {
                dest = get_env_def("DEST_TO_MEDIA", "");
                if (dest.empty()) dest = "sip:vani@127.0.0.1:5070";
                PJ_LOG(3, (THIS_FILE, "[jio-sip] Pre-route: using media server"));
            }
        } else {
            dest = get_env_def("DEST_TO_LOCAL", "");
            if (dest == "softphone") {
                if (!have_external_softphone) {
                    PJ_LOG(1, (THIS_FILE, "[jio-sip] Softphone fallback requested but no softphone is registered"));
                    pjsua_call_answer(call_id, 480, NULL, NULL);
                    return;
                }
                dest = g_external_softphone_contact;
            }
            if (dest.empty()) {
                if (!g_registered_softphone_contact.empty()) {
                    dest = g_registered_softphone_contact;
                } else {
                    dest = "sip:100@127.0.0.1:5060";
                }
            }
        }

        std::string clean_dest = sanitize_sip_uri(dest);
        if (clean_dest.front() != '<') clean_dest = "<" + clean_dest + ">";

        PJ_LOG(3, (THIS_FILE, "Ringing local softphone: %s", clean_dest.c_str()));
        pjsua_call_answer(call_id, 180, NULL, NULL);

        pjsua_call_setting call_opt;
        pjsua_call_setting_default(&call_opt);
        call_opt.aud_cnt = 1;
        call_opt.vid_cnt = 0;

        pj_str_t dial_uri = pj_str((char*)clean_dest.c_str());
        pjsua_call_id out_id;

        /* Forward the real PSTN caller to the local softphone / SIP bridge. */
        pjsua_msg_data msg_data;
        pjsua_msg_data_init(&msg_data);
        pj_pool_t *hdr_pool = nullptr;
        if (!caller.empty() || have_external_softphone) {
            hdr_pool = pjsua_pool_create("caller_hdr", 1024, 1024);
            if (hdr_pool) {
                if (!caller.empty()) {
                    pj_str_t h_caller = pj_str((char*)"X-Jio-Caller-ID");
                    pj_str_t v_caller = pj_str((char*)caller.c_str());
                    pj_list_insert_before(
                        &msg_data.hdr_list,
                        pjsip_generic_string_hdr_create(hdr_pool, &h_caller, &v_caller));

                    std::string realm = get_env_def("SIP_REALM", "br.wln.ims.jio.com");
                    std::string pai = "<sip:" + caller + "@" + realm + ">";
                    pj_str_t h_pai = pj_str((char*)"P-Asserted-Identity");
                    pj_str_t v_pai = pj_str((char*)pai.c_str());
                    pj_list_insert_before(
                        &msg_data.hdr_list,
                        pjsip_generic_string_hdr_create(hdr_pool, &h_pai, &v_pai));
                    PJ_LOG(3, (THIS_FILE, "Forwarding caller id %s to local softphone", caller.c_str()));
                }
                if (have_external_softphone && !local_softphone_route) {
                    pj_str_t h_softphone = pj_str((char*)"X-Vani-Softphone-Contact");
                    pj_str_t v_softphone = pj_str((char*)g_external_softphone_contact.c_str());
                    pj_list_insert_before(
                        &msg_data.hdr_list,
                        pjsip_generic_string_hdr_create(hdr_pool, &h_softphone, &v_softphone));
                }
            }
        }

        pj_status_t status = pjsua_call_make_call(g_loc_acc_id, &dial_uri,
                                                  &call_opt, NULL, &msg_data, &out_id);
        if (hdr_pool) pj_pool_release(hdr_pool);
        if (status != PJ_SUCCESS) {
            PJ_LOG(1, (THIS_FILE, "Failed to ring softphone %s (status=%d)", clean_dest.c_str(), status));
            pjsua_call_hangup(call_id, 486, NULL, NULL);
            return;
        }

        if (call_id >= 0 && call_id < MAX_CALLS &&
            out_id >= 0 && out_id < MAX_CALLS) {
            g_peer_map[call_id] = out_id;
            g_peer_map[out_id]  = call_id;
            g_bleg[call_id] = PJ_FALSE;   /* A-leg: Jio inbound */
            g_bleg[out_id]  = PJ_TRUE;    /* B-leg: call to softphone */
            PJ_LOG(3, (THIS_FILE, "Mapped Jio IMS call %d <-> Softphone call %d", call_id, out_id));
        } else {
            pjsua_call_hangup(out_id, 500, NULL, NULL);
            pjsua_call_hangup(call_id, 500, NULL, NULL);
        }
        return;
    }

    /* CASE 2: OUTGOING CALL FROM LOCAL SOFTPHONE -> Dial Out via Jio IMS */
    if (local_auth_required()) {
        const std::string source = rdata ? rdata->pkt_info.src_name : "";
        if (!local_source_allowed(source)) {
            PJ_LOG(1, (THIS_FILE, "Rejecting local call from %s (source has no live REGISTER)", source.c_str()));
            pjsua_call_answer(call_id, 403, NULL, NULL);
            return;
        }
    }

    if (g_up_acc_id == PJSUA_INVALID_ID) {
        PJ_LOG(1, (THIS_FILE, "Upstream account not initialized. Rejecting call."));
        pjsua_call_answer(call_id, 503, NULL, NULL);
        return;
    }

    /* Check if upstream account is actually registered (status 200) */
    pjsua_acc_info up_ai;
    pjsua_acc_get_info(g_up_acc_id, &up_ai);
    if (up_ai.status != 200) {
        std::cout << "[jio-sip] WARNING: Rejecting call - Upstream Jio IMS is not registered (status=" 
                  << up_ai.status << "). Please check router / registration." << std::endl;
        PJ_LOG(1, (THIS_FILE, "Upstream account not registered (status=%d). Rejecting call 503.", up_ai.status));
        if (g_403_notified || up_ai.status == 403) {
            pj_str_t reason = pj_str((char*)"Jio OTP Re-auth Required");
            pjsua_call_answer(call_id, 503, &reason, NULL);
        } else {
            pjsua_call_answer(call_id, 503, NULL, NULL);
        }
        return;
    }
    /* The softphone's Request-URI carries the number to dial. */
    std::string local_uri(ci.local_info.ptr, ci.local_info.slen);
    std::string user = local_uri;
    auto sip_pos = user.find("sip:");
    if (sip_pos == std::string::npos) sip_pos = user.find("sips:");
    if (sip_pos != std::string::npos) {
        auto colon = user.find(':', sip_pos);
        if (colon != std::string::npos) user = user.substr(colon + 1);
    }
    auto at = user.find('@');
    if (at != std::string::npos) user = user.substr(0, at);
    auto gt = user.find('>');
    if (gt != std::string::npos) user = user.substr(0, gt);

    user = normalize_jio_number(user);
    if (user.empty()) {
        PJ_LOG(1, (THIS_FILE, "No number in request URI"));
        pjsua_call_hangup(call_id, 484, NULL, NULL);
        return;
    }

    const std::string default_tmpl =
        "sip:{user}@" + get_env_def("SIP_REALM", "br.wln.ims.jio.com") + ";transport=tls";
    std::string dest = sanitize_sip_uri(get_env_def("DEST_TO_UPSTREAM_TMPL", default_tmpl.c_str()));
    auto tmpl_user_pos = dest.find("{user}");
    if (tmpl_user_pos != std::string::npos) {
        dest.replace(tmpl_user_pos, 6, user);
    }

    std::string clean_dest = sanitize_sip_uri(dest);
    if (clean_dest.empty()) {
        PJ_LOG(1, (THIS_FILE, "No destination template configured"));
        pjsua_call_hangup(call_id, 480, NULL, NULL);
        return;
    }
    if (clean_dest.front() != '<') clean_dest = "<" + clean_dest + ">";

    PJ_LOG(3, (THIS_FILE, "Dialing upstream destination: %s", clean_dest.c_str()));
    pjsua_call_answer(call_id, 180, NULL, NULL);

    pjsua_call_setting call_opt;
    pjsua_call_setting_default(&call_opt);
    call_opt.aud_cnt = 1;
    call_opt.vid_cnt = 0;

    pj_str_t dial_uri = pj_str((char*)clean_dest.c_str());
    pjsua_call_id out_id;

    pjsua_msg_data msg_data;
    pjsua_msg_data_init(&msg_data);
    pj_pool_t *hdr_pool = nullptr;
    if (get_env_def("ENABLE_IDENTITY_HDRS", "0") == "1") {
        hdr_pool = pjsua_pool_create("up_id_hdr", 1024, 1024);
        std::string pub_uri = sanitize_sip_uri(get_env_def("PUBLIC_ID", ""));
        if (hdr_pool && !pub_uri.empty()) {
            std::string pai_str = "<" + pub_uri + ">";
            pj_str_t h_pai = pj_str((char*)"P-Asserted-Identity");
            pj_str_t v_pai = pj_str((char*)pai_str.c_str());
            pj_list_insert_before(&msg_data.hdr_list, pjsip_generic_string_hdr_create(hdr_pool, &h_pai, &v_pai));

            std::string ppi_uri = pub_uri;
            if (ppi_uri.find(";user=") == std::string::npos) ppi_uri += ";user=phone";
            std::string ppi_str = "<" + ppi_uri + ">";
            pj_str_t h_ppi = pj_str((char*)"P-Preferred-Identity");
            pj_str_t v_ppi = pj_str((char*)ppi_str.c_str());
            pj_list_insert_before(&msg_data.hdr_list, pjsip_generic_string_hdr_create(hdr_pool, &h_ppi, &v_ppi));

            std::string rpid_str = "<" + pub_uri + ">;party=calling;id-type=subscriber;screen=yes;privacy=off";
            pj_str_t h_rpid = pj_str((char*)"Remote-Party-ID");
            pj_str_t v_rpid = pj_str((char*)rpid_str.c_str());
            pj_list_insert_before(&msg_data.hdr_list, pjsip_generic_string_hdr_create(hdr_pool, &h_rpid, &v_rpid));
        }
    }

    pj_status_t status = pjsua_call_make_call(g_up_acc_id, &dial_uri,
                                              &call_opt, NULL, &msg_data, &out_id);
    if (hdr_pool) pj_pool_release(hdr_pool);
    if (status != PJ_SUCCESS) {
        PJ_LOG(1, (THIS_FILE, "Failed to dial upstream %s (status=%d)", clean_dest.c_str(), status));
        pjsua_call_hangup(call_id, 500, NULL, NULL);
        return;
    }

    if (call_id >= 0 && call_id < MAX_CALLS &&
        out_id >= 0 && out_id < MAX_CALLS) {
        g_peer_map[call_id] = out_id;
        g_peer_map[out_id]  = call_id;
        g_bleg[call_id] = PJ_FALSE;   /* A-leg: softphone */
        g_bleg[out_id]  = PJ_TRUE;    /* B-leg: call to Jio */
        PJ_LOG(3, (THIS_FILE, "Mapped inbound %d <-> outbound %d", call_id, out_id));
    } else {
        PJ_LOG(1, (THIS_FILE, "Call ID out of range, tearing down"));
        pjsua_call_hangup(out_id, 500, NULL, NULL);
        pjsua_call_hangup(call_id, 500, NULL, NULL);
    }
}

static int g_consecutive_503_count = 0;

static void configure_upstream_account(pjsua_acc_config &up_acc_cfg, std::string &out_reg_host, std::string &out_reg_port) {
    static std::string s_clean_pub;
    static std::string s_reg_uri;
    static std::string s_proxy_uri;
    static std::string s_auth;
    static std::string s_pass;
    static std::string s_instance_str;
    static std::string s_contact_params;

    std::string pub_id  = get_env_def("PUBLIC_ID", "sip:+910000000000@br.wln.ims.jio.com");
    s_auth  = get_env_def("SIP_AUTH_USER", "910000000000@br.wln.ims.jio.com");
    s_pass  = get_env_def("SIP_PASSWORD", "");
    if (s_pass.empty()) s_pass = get_env_def("AUTH_PASS", "");
    std::string s_realm = get_env_def("SIP_REALM", "br.wln.ims.jio.com");
    out_reg_host = get_env_def("PROXY_HOST", get_env_def("REGISTRAR_HOST", "192.168.29.1").c_str());
    out_reg_port = get_env_def("PROXY_PORT", get_env_def("REGISTRAR_PORT", "5068").c_str());

    s_clean_pub = sanitize_sip_uri(pub_id);
    if (!s_clean_pub.empty() && s_clean_pub.front() != '<') s_clean_pub = "<" + s_clean_pub + ">";

    s_reg_uri = get_env_def("UP_REG_URI", ("sip:" + s_realm + ";transport=tls").c_str());

    /* Prefer an explicit UP_PROXY. Otherwise build it from the router IP,
     * which is what the built-in provisioner writes. */
    const char *explicit_proxy = getenv("UP_PROXY");
    if (explicit_proxy && *explicit_proxy) {
        s_proxy_uri = explicit_proxy;
    } else {
        s_proxy_uri = "sip:" + out_reg_host + ":" + out_reg_port + ";transport=tls;lr";
    }

    pjsua_acc_config_default(&up_acc_cfg);
    up_acc_cfg.id = pj_str((char*)s_clean_pub.c_str());
    up_acc_cfg.reg_uri = pj_str((char*)s_reg_uri.c_str());
    up_acc_cfg.transport_id = g_tls_tid;
    up_acc_cfg.register_on_acc_add = PJ_TRUE;
    up_acc_cfg.reg_timeout = std::stoi(get_env_def("UP_REG_EXPIRES", "86400"));
    if (up_acc_cfg.reg_timeout < 3600) up_acc_cfg.reg_timeout = 86400;

    up_acc_cfg.proxy[0] = pj_str((char*)s_proxy_uri.c_str());
    up_acc_cfg.proxy_cnt = 1;

    up_acc_cfg.use_rfc5626 = PJ_TRUE;
    up_acc_cfg.ka_interval = std::stoi(get_env_def("KEEPALIVE", "15"));

    std::string uuid_val = get_env_def("UUID", "00000000-0000-1000-8000-00001AE07D9A");
    std::transform(uuid_val.begin(), uuid_val.end(), uuid_val.begin(),
                   [](unsigned char c) { return (char)std::toupper(c); });
    s_instance_str = "<" + uuid_val + ">";
    g_up_instance_quoted = "\"" + s_instance_str + "\"";
    up_acc_cfg.rfc5626_instance_id = pj_str((char*)s_instance_str.c_str());
    up_acc_cfg.rfc5626_reg_id = pj_str((char*)"1");

    s_contact_params = get_env_def(
        "UP_REG_CONTACT_URI_PARAMS",
        ";+g.3gpp.icsi-ref=\"urn%3Aurn-7%3A3gpp-service.ims.icsi.mmtel\""
        ";+g.3gpp.iari-ref=\"urn%3Aurn-7%3A3gpp-application.ims.iari.rcs.jio.eucr\""
        ";+g.gsma.rcs.telephony=\"none\";video;+u.jio.jfv;q=0.5");
    if (!s_contact_params.empty()) {
        up_acc_cfg.reg_contact_params = pj_str((char*)s_contact_params.c_str());
    }

    up_acc_cfg.cred_count = 1;
    up_acc_cfg.cred_info[0].realm = pj_str((char*)"*");
    up_acc_cfg.cred_info[0].scheme = pj_str((char*)"digest");
    up_acc_cfg.cred_info[0].username = pj_str((char*)s_auth.c_str());
    up_acc_cfg.cred_info[0].data_type = PJSIP_CRED_DATA_PLAIN_PASSWD;
    up_acc_cfg.cred_info[0].data = pj_str((char*)s_pass.c_str());
}

static void on_reg_state(pjsua_acc_id acc_id) {
    pjsua_acc_info ai;
    pjsua_acc_get_info(acc_id, &ai);

    PJ_LOG(3, (THIS_FILE, "Account %d reg status: %d (%.*s)",
               acc_id, ai.status,
               (int)ai.status_text.slen, ai.status_text.ptr));

    if (ai.status == 200) {
        g_consecutive_503_count = 0;
        g_403_notified = false;
        std::cout << "\n===================================================\n";
        std::cout << "[jio-sip] SUCCESS: Registered with Jio IMS!\n";
        std::cout << "===================================================\n\n";
    } else if (ai.status == 403) {
        g_consecutive_503_count = 0;
        if (!g_403_notified) {
            g_403_notified = true;
            std::cout << "\n===================================================\n";
            std::cout << "[jio-sip] ERROR 403: Device Not Whitelisted / Credentials Expired.\n";
            notify_reauth_required("Jio IMS returned 403 Forbidden (Device Not Whitelisted / Credentials Expired).");
            std::cout << "===================================================\n\n";
        }
    } else if (ai.status == 503 || ai.status == 500) {
        g_consecutive_503_count++;
        std::cout << "\n===================================================\n";
        std::cout << "[jio-sip] WARNING " << ai.status << ": Connection Refused / Service Unavailable by Jio Router (attempt " 
                  << g_consecutive_503_count << ").\n";
        std::cout << "[jio-sip] Will retry registration shortly. Check router IP/network connectivity.\n";
        std::cout << "===================================================\n\n";
    } else if (ai.status == 401) {
        std::cout << "[jio-sip] Notice 401: Challenge received, sending MD5 credentials...\n";
    }
}

static void set_codecs() {
    const pj_str_t amrwb = pj_str((char*)"AMR-WB");
    const pj_str_t amr   = pj_str((char*)"AMR");
    const pj_str_t g722  = pj_str((char*)"G722/");
    const pj_str_t pcmu  = pj_str((char*)"PCMU");
    const pj_str_t pcma  = pj_str((char*)"PCMA");

    pjsua_codec_info c[64];
    unsigned n = PJ_ARRAY_SIZE(c);
    if (pjsua_enum_codecs(c, &n) != PJ_SUCCESS) return;

    for (unsigned i = 0; i < n; i++) {
        const bool is_amrwb = pj_strstr(&c[i].codec_id, &amrwb) != nullptr;
        const bool is_amr   = pj_strstr(&c[i].codec_id, &amr) != nullptr;
        const bool is_g722  = pj_strstr(&c[i].codec_id, &g722) != nullptr;
        const bool is_pcmu  = pj_strstr(&c[i].codec_id, &pcmu) != nullptr;
        const bool is_pcma  = pj_strstr(&c[i].codec_id, &pcma) != nullptr;

        if (is_amrwb)     pjsua_codec_set_priority(&c[i].codec_id, 255);
        else if (is_amr)  pjsua_codec_set_priority(&c[i].codec_id, 254);
        else if (is_pcmu) pjsua_codec_set_priority(&c[i].codec_id, 250);
        else if (is_pcma) pjsua_codec_set_priority(&c[i].codec_id, 248);
        else if (is_g722) pjsua_codec_set_priority(&c[i].codec_id, 246);
        else              pjsua_codec_set_priority(&c[i].codec_id, 0);

        pjmedia_codec_param param;
        if (pjsua_codec_get_param(&c[i].codec_id, &param) != PJ_SUCCESS) continue;

        /* 20 ms packets for both AMR and G.711. */
        if (param.info.frm_ptime != 0 && 20 % param.info.frm_ptime == 0)
            param.setting.frm_per_pkt = 20 / param.info.frm_ptime;

        if (is_amr) {
            param.setting.dec_fmtp.cnt = 2;
            param.setting.dec_fmtp.param[0].name = pj_str((char*)"octet-align");
            param.setting.dec_fmtp.param[0].val  = pj_str((char*)"1");
            param.setting.dec_fmtp.param[1].name = pj_str((char*)"mode-set");
            param.setting.dec_fmtp.param[1].val  = is_amrwb
                ? pj_str((char*)"0,1,2,3,4,5,6,7,8")
                : pj_str((char*)"0,1,2,3,4,5,6,7");
        }

        param.setting.vad = 0;
        param.setting.cng = 0;
        param.setting.plc = 1;
        pjsua_codec_set_param(&c[i].codec_id, &param);
    }
}



static int run_b2bua_server() {
    signal(SIGINT, signal_handler);
    signal(SIGTERM, signal_handler);
    signal(SIGPIPE, SIG_IGN);

    if (!is_env_valid()) {
        std::cerr << "[jio-sip] ERROR: SIP credentials are missing. "
                     "Configure the Jio bridge from the Vani dashboard." << std::endl;
        return 1;
    }

    g_local_user = get_env_def("LOCAL_USER", "");
    g_local_pass = get_env_def("LOCAL_PASSWORD", "");
    g_local_realm = get_env_def("LOCAL_REALM", "jio-sip");
    g_local_nonce = std::to_string((long long)std::time(nullptr)) + "-" + std::to_string((long long)getpid());
    if (g_local_user.empty() != g_local_pass.empty()) {
        std::cerr << "[jio-sip] WARNING: LOCAL_USER and LOCAL_PASSWORD must both be set; "
                     "local auth is disabled." << std::endl;
        g_local_user.clear();
        g_local_pass.clear();
    } else if (!g_local_user.empty()) {
        std::cout << "[jio-sip] local SIP auth enabled for user " << g_local_user << std::endl;
    }

    for (int i = 0; i < MAX_CALLS; i++) {
        g_peer_map[i] = PJSUA_INVALID_ID;
        g_bleg[i] = PJ_FALSE;
    }

    pj_status_t status = pjsua_create();
    if (status != PJ_SUCCESS) return 1;

    pjsua_config cfg;
    pjsua_logging_config log_cfg;
    pjsua_media_config media_cfg;

    pjsua_config_default(&cfg);
    cfg.max_calls = MAX_CALLS;
    cfg.cb.on_incoming_call   = &on_incoming_call;
    cfg.cb.on_call_state      = &on_call_state;
    cfg.cb.on_call_media_state = &on_call_media_state;
    cfg.cb.on_call_sdp_created = &on_call_sdp_created;
    cfg.cb.on_reg_state       = &on_reg_state;
    cfg.cb.on_dtmf_digit      = &on_dtmf_digit;

    std::string dns_servers = get_env_def("DNS_SERVERS", "192.168.29.1");
    static std::string ns_storage[4];
    if (!dns_servers.empty()) {
        unsigned ns_count = 0;

        std::stringstream ss(dns_servers);
        std::string item;
        while (std::getline(ss, item, ',') && ns_count < 4) {
            item = trim(item);
            if (!item.empty()) {
                ns_storage[ns_count] = item;
                cfg.nameserver[ns_count] = pj_str((char*)ns_storage[ns_count].c_str());
                ns_count++;
            }
        }

        if (ns_count > 0) {
            cfg.nameserver_count = ns_count;
            std::cout << "[jio-sip] Configured " << ns_count << " DNS nameserver(s)" << std::endl;
        }
    }

    std::string user_agent = get_env_def("USER_AGENT", "JUICEJFV-1.3.32");
    cfg.user_agent = pj_str((char*)user_agent.c_str());

    pjsua_logging_config_default(&log_cfg);
    log_cfg.level = std::stoi(get_env_def("LOG_LEVEL", "4"));
    /* pjsip writes to stdout by default; systemd/journald captures it. */

    pjsip_cfg()->tls.keep_alive_interval = 10;
    pjsip_cfg()->tcp.keep_alive_interval = 10;

    pjsua_media_config_default(&media_cfg);
    /* AMR-WB is 16 kHz; keep the conference bridge wideband. */
    media_cfg.clock_rate = 16000;
    media_cfg.snd_clock_rate = 16000;
    media_cfg.audio_frame_ptime = 20;
    media_cfg.ptime = 20;
    media_cfg.snd_auto_close_time = 0;
    media_cfg.quality = 10;
    media_cfg.ec_tail_len = 0;
    media_cfg.no_vad = PJ_TRUE;
    media_cfg.jb_max = 300;
    media_cfg.jb_min_pre = 20;
    media_cfg.jb_init = 40;
    media_cfg.jb_max_pre = 80;

    status = pjsua_init(&cfg, &log_cfg, &media_cfg);
    if (status != PJ_SUCCESS) {
        pjsua_destroy();
        return 1;
    }


    /* UDP Transport (Local media server + optional softphones). Defaults to
     * loopback so the SIP listener is not exposed until the dashboard enables
     * it. Exposing requires local SIP auth. */
    pjsua_transport_config udp_cfg;
    pjsua_transport_config_default(&udp_cfg);
    int local_port = std::stoi(get_env_def("LOCAL_PORT", "5061"));
    std::string local_bind = get_env_def("LOCAL_BIND", "127.0.0.1");
    if (local_bind.empty()) local_bind = "127.0.0.1";
    const bool loopback_bind = (local_bind == "127.0.0.1" ||
                                local_bind == "::1" ||
                                local_bind == "localhost");
    if (!loopback_bind && !local_auth_required()) {
        std::cerr << "[jio-sip] refusing to expose SIP without LOCAL_USER/LOCAL_PASSWORD; "
                     "binding 127.0.0.1" << std::endl;
        local_bind = "127.0.0.1";
    }
    udp_cfg.port = local_port;
    udp_cfg.bound_addr = pj_str((char *)local_bind.c_str());

    status = pjsua_transport_create(PJSIP_TRANSPORT_UDP, &udp_cfg, &g_udp_tid);
    if (status != PJ_SUCCESS) {
        std::cout << "[jio-sip] ERROR: Failed to bind to UDP " << local_bind << ":" << local_port
                  << " (port already in use). Exiting." << std::endl;
        PJ_LOG(1, (THIS_FILE, "Error creating SIP UDP transport on %s:%d", local_bind.c_str(), local_port));
        pjsua_destroy();
        return 1;
    }
    std::cout << "[jio-sip] local SIP bind: " << local_bind << ":" << local_port
              << (local_auth_required() ? " (auth required)" : " (no auth)") << std::endl;

    /* Upstream TLS Transport (Jio Router at 192.168.29.1:5068) */
    pjsua_transport_config tls_cfg;
    pjsua_transport_config_default(&tls_cfg);
    tls_cfg.port = 0; /* Ephemeral port for outgoing TLS */

#if defined(PJSIP_TLSV1_2_METHOD)
    tls_cfg.tls_setting.method = PJSIP_TLSV1_2_METHOD;
#endif
    tls_cfg.tls_setting.verify_server = PJ_FALSE;
    tls_cfg.tls_setting.verify_client = PJ_FALSE;

    status = pjsua_transport_create(PJSIP_TRANSPORT_TLS, &tls_cfg, &g_tls_tid);
    if (status != PJ_SUCCESS) {
        PJ_LOG(1, (THIS_FILE, "Error creating SIP TLS transport (status=%d)", status));
        pjsua_destroy();
        return 1;
    }

    status = pjsua_start();
    if (status != PJ_SUCCESS) {
        pjsua_destroy();
        return 1;
    }

    /* Register custom REGISTER handler module */
    pjsip_endpt_register_module(pjsua_get_pjsip_endpt(), &mod_b2bua_reg);

    pjsua_set_null_snd_dev();
    set_codecs();

    /* Local Listener Account */
    pjsua_acc_config loc_acc_cfg;
    pjsua_acc_config_default(&loc_acc_cfg);
    loc_acc_cfg.id = pj_str((char*)"sip:b2bua@0.0.0.0");
    loc_acc_cfg.register_on_acc_add = PJ_FALSE;
    loc_acc_cfg.transport_id = g_udp_tid;

    status = pjsua_acc_add(&loc_acc_cfg, PJ_TRUE, &g_loc_acc_id);
    if (status != PJ_SUCCESS) {
        PJ_LOG(1, (THIS_FILE, "Error adding local account"));
        g_running = false;
        pjsua_destroy();
        return 1;
    }

    /* Upstream Jio IMS Account */
    std::string reg_host;
    std::string reg_port;
    pjsua_acc_config up_acc_cfg;
    configure_upstream_account(up_acc_cfg, reg_host, reg_port);

    status = pjsua_acc_add(&up_acc_cfg, PJ_TRUE, &g_up_acc_id);
    if (status != PJ_SUCCESS) {
        PJ_LOG(1, (THIS_FILE, "Error adding upstream Jio IMS account (status=%d)", status));
        g_running = false;
        pjsua_destroy();
        return 1;
    }

    std::cout << "[jio-sip] B2BUA running. Local UDP:" << get_env_def("LOCAL_PORT", "5061")
              << " Upstream TLS:" << reg_port << " DNS:" << reg_host
              << " Press Ctrl+C to stop." << std::endl;

    while (g_running) {
        pjsua_handle_events(100);
    }

    std::cout << "[jio-sip] Shutting down..." << std::endl;
    g_running = false;
    pjsua_destroy();
    return 0;
}


int engine_main(int argc, char *argv[]) {
    setvbuf(stdout, NULL, _IONBF, 0);
    setvbuf(stderr, NULL, _IONBF, 0);

    for (int i = 1; i < argc; ++i) {
        std::string arg(argv[i]);
        if (arg == "--help" || arg == "-h") {
            std::cout << "Usage: jio-sip engine [OPTIONS]\n"
                      << "  --env <path>   Load config from an env file (standalone debugging only)\n"
                      << "  --help, -h     Show this help message\n\n"
                      << "Runtime configuration normally comes from jio-sipd, which receives it\n"
                      << "from the Vani backend over the control socket.\n";
            return 0;
        } else if (arg == "--env" && i + 1 < argc) {
            g_explicit_env_path = argv[++i];
        }
    }

    signal(SIGPIPE, SIG_IGN);

    if (!g_explicit_env_path.empty()) {
        load_env_file(g_explicit_env_path);
    }

    return run_b2bua_server();
}
