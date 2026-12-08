/*
 * daemon.cpp - jio-sipd / jio-sip control plane.
 *
 * Backend-managed daemon:
 *   jio-sipd                 daemon (also: jio-sip daemon)
 *   jio-sip status|up|down   CLI over a Unix socket
 *   jio-sip engine ...       internal SIP engine (spawned by the daemon)
 *
 * Credentials are owned by the Vani backend. The backend accepts the OTP
 * flow, encrypts the Jio credentials at rest, and pushes the runtime config
 * to this daemon with the CONFIG command over the control socket. The daemon
 * keeps the config in memory only and passes it to the engine as environment
 * variables; it never writes credentials to disk and never prompts for OTP.
 */

#include <algorithm>
#include <array>
#include <cerrno>
#include <chrono>
#include <csignal>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <cctype>
#include <deque>
#include <fcntl.h>
#include <fstream>
#include <ifaddrs.h>
#include <iostream>
#include <map>
#include <net/if.h>
#include <netdb.h>
#include <netinet/in.h>
#include <poll.h>
#include <sstream>
#include <string>
#include <string_view>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <sys/types.h>
#include <sys/un.h>
#include <sys/wait.h>
#include <thread>
#include <unistd.h>
#include <vector>

extern int engine_main(int argc, char *argv[]);

namespace {

constexpr const char *kDefaultSocket = "/run/jio-sip/control.sock";
constexpr const char *kVersion       = "0.2.0";
constexpr std::size_t kRingMax       = 500;
constexpr std::size_t kMaxRequest    = 65536;

volatile sig_atomic_t g_shutdown = 0;

std::string trim(std::string_view s) {
    auto first = s.find_first_not_of(" \t\r\n");
    if (first == std::string_view::npos) return {};
    auto last = s.find_last_not_of(" \t\r\n");
    return std::string(s.substr(first, last - first + 1));
}

std::string base_name(const std::string &path) {
    auto pos = path.find_last_of('/');
    return pos == std::string::npos ? path : path.substr(pos + 1);
}

std::string dir_name(const std::string &path) {
    auto pos = path.find_last_of('/');
    if (pos == std::string::npos) return ".";
    if (pos == 0) return "/";
    return path.substr(0, pos);
}

void ensure_dir(const std::string &path) {
    if (path.empty() || path == "." || path == "/") return;
    struct stat st {};
    if (::stat(path.c_str(), &st) == 0 && S_ISDIR(st.st_mode)) return;
    ::mkdir(path.c_str(), 0755);
}

std::string default_socket_path() {
    const char *env = std::getenv("JIO_SIP_SOCKET");
    return (env && *env) ? env : kDefaultSocket;
}

/* ------------------------------------------------------------------ */
/* Base64 (standard alphabet, padding optional)                       */
/* ------------------------------------------------------------------ */

bool base64_decode(const std::string &in, std::string &out) {
    std::array<int, 256> table;
    table.fill(-1);
    const char *alphabet =
        "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    for (int i = 0; alphabet[i]; ++i) {
        table[static_cast<unsigned char>(alphabet[i])] = i;
    }

    int bits = 0;
    unsigned int accum = 0;
    for (unsigned char c : in) {
        if (std::isspace(c)) continue;
        if (c == '=') break;
        int value = table[c];
        if (value < 0) return false;
        accum = (accum << 6) | static_cast<unsigned int>(value);
        bits += 6;
        if (bits >= 8) {
            bits -= 8;
            out.push_back(static_cast<char>((accum >> bits) & 0xff));
        }
    }
    return true;
}

/* Runtime config keys the backend is allowed to push. */
bool allowed_config_key(const std::string &key) {
    static const std::array<const char *, 28> keys = {{
        "PUBLIC_ID",
        "SIP_AUTH_USER",
        "SIP_PASSWORD",
        "SIP_REALM",
        "PROXY_HOST",
        "PROXY_PORT",
        "REGISTRAR_HOST",
        "REGISTRAR_PORT",
        "DNS_SERVERS",
        "HOSTNAME_OVERRIDE",
        "UUID",
        "USER_AGENT",
        "LOCAL_PORT",
        "LOCAL_BIND",
        "LOCAL_USER",
        "LOCAL_PASSWORD",
        "LOCAL_REALM",
        "UP_REG_URI",
        "UP_PROXY",
        "UP_REG_EXPIRES",
        "UP_REG_CONTACT_URI_PARAMS",
        "KEEPALIVE",
        "LOG_LEVEL",
        "DEST_TO_UPSTREAM_TMPL",
        "DEST_TO_LOCAL",
        "DEST_TO_MEDIA",
        "VANI_ROUTE_URL",
        "ENABLE_IDENTITY_HDRS",
    }};
    return std::find_if(keys.begin(), keys.end(), [&](const char *candidate) {
               return key == candidate;
           }) != keys.end();
}

void clear_engine_env() {
    static const char *keys[] = {
        "PUBLIC_ID", "SIP_AUTH_USER", "SIP_PASSWORD", "SIP_REALM",
        "AUTH_PASS", "PROXY_HOST", "PROXY_PORT", "REGISTRAR_HOST",
        "REGISTRAR_PORT", "DNS_SERVERS", "HOSTNAME_OVERRIDE", "UUID",
        "USER_AGENT", "LOCAL_PORT", "LOCAL_BIND", "LOCAL_USER", "LOCAL_PASSWORD",
        "LOCAL_REALM", "UP_REG_URI", "UP_PROXY", "UP_REG_EXPIRES",
        "UP_REG_CONTACT_URI_PARAMS", "KEEPALIVE", "LOG_LEVEL",
        "DEST_TO_UPSTREAM_TMPL", "DEST_TO_LOCAL", "DEST_TO_MEDIA", "VANI_ROUTE_URL",
        "ENABLE_IDENTITY_HDRS",
        "B2BUA_ENV_FILE",
    };
    for (const char *key : keys) ::unsetenv(key);
}

void apply_engine_env(const std::map<std::string, std::string> &config) {
    clear_engine_env();
    for (const auto &[key, value] : config) {
        ::setenv(key.c_str(), value.c_str(), 1);
    }
    ::setenv("JIO_SIP_MANAGED", "1", 1);
}

int connect_control(const std::string &socket_path) {
    int fd = ::socket(AF_UNIX, SOCK_STREAM, 0);
    if (fd < 0) return -1;

    struct timeval tv {};
    tv.tv_sec = 10;
    ::setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    ::setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &tv, sizeof(tv));

    sockaddr_un addr {};
    addr.sun_family = AF_UNIX;
    if (socket_path.size() >= sizeof(addr.sun_path)) {
        ::close(fd);
        return -1;
    }
    std::strncpy(addr.sun_path, socket_path.c_str(), sizeof(addr.sun_path) - 1);

    if (::connect(fd, reinterpret_cast<sockaddr *>(&addr), sizeof(addr)) != 0) {
        ::close(fd);
        return -1;
    }
    return fd;
}

bool write_all(int fd, const std::string &data) {
    const char *p = data.data();
    std::size_t left = data.size();
    while (left > 0) {
        ssize_t n = ::write(fd, p, left);
        if (n <= 0) return false;
        p += n;
        left -= static_cast<std::size_t>(n);
    }
    return true;
}

std::string read_all(int fd) {
    std::string out;
    char buf[4096];
    for (;;) {
        ssize_t n = ::read(fd, buf, sizeof(buf));
        if (n > 0) {
            out.append(buf, static_cast<std::size_t>(n));
            continue;
        }
        if (n == 0) break;
        if (errno == EINTR) continue;
        break;
    }
    return out;
}

std::string request(const std::string &socket_path, const std::string &command) {
    int fd = connect_control(socket_path);
    if (fd < 0) {
        return "ERROR: jio-sipd is not running (socket " + socket_path + ")\n";
    }
    write_all(fd, command + "\n");
    std::string response = read_all(fd);
    ::close(fd);
    return response;
}

class Daemon {
public:
    explicit Daemon(std::string socket_path)
        : socket_path_(std::move(socket_path)) {}

    int run() {
        ensure_dir(dir_name(socket_path_));
        ::unlink(socket_path_.c_str());

        listen_fd_ = ::socket(AF_UNIX, SOCK_STREAM, 0);
        if (listen_fd_ < 0) {
            std::perror("socket");
            return 1;
        }

        sockaddr_un addr {};
        addr.sun_family = AF_UNIX;
        if (socket_path_.size() >= sizeof(addr.sun_path)) {
            std::cerr << "socket path too long\n";
            return 1;
        }
        std::strncpy(addr.sun_path, socket_path_.c_str(), sizeof(addr.sun_path) - 1);

        if (::bind(listen_fd_, reinterpret_cast<sockaddr *>(&addr), sizeof(addr)) != 0) {
            std::perror("bind");
            return 1;
        }
        ::chmod(socket_path_.c_str(), 0600);
        if (::listen(listen_fd_, 8) != 0) {
            std::perror("listen");
            return 1;
        }

        registration_ = "needs_config";

        std::signal(SIGPIPE, SIG_IGN);
        std::signal(SIGINT, &Daemon::signal_handler);
        std::signal(SIGTERM, &Daemon::signal_handler);

        std::cout << "[jio-sipd] control socket: " << socket_path_ << "\n";
        std::cout << "[jio-sipd] waiting for backend configuration\n";

        while (!g_shutdown) {
            poll_loop();
            reap_engine();
            maybe_restart();
        }

        std::cout << "[jio-sipd] shutting down\n";
        stop_engine();
        if (listen_fd_ >= 0) ::close(listen_fd_);
        ::unlink(socket_path_.c_str());
        return 0;
    }

private:
    static void signal_handler(int) { g_shutdown = 1; }

    void log_line(const std::string &line) {
        std::cout << line << "\n";
        std::cout.flush();
        ring_.push_back(line);
        while (ring_.size() > kRingMax) ring_.pop_front();
        if (!line.empty() && line.find_first_not_of("=- \t\r") != std::string::npos) {
            last_line_ = line;
        }

        if (line.find("SUCCESS: Registered with Jio IMS") != std::string::npos) {
            registration_ = "registered";
            backoff_ms_ = 1000;
            next_restart_ = 0;
        } else if (line.find("ERROR 403") != std::string::npos) {
            registration_ = "auth_required";
        } else if (line.find("WARNING 503") != std::string::npos ||
                   line.find("WARNING 500") != std::string::npos) {
            registration_ = "upstream_unavailable";
        } else if (line.find("B2BUA running") != std::string::npos) {
            if (registration_ != "registered") registration_ = "starting";
        } else if (line.find("Shutting down") != std::string::npos) {
            registration_ = "stopped";
        }
    }

    void read_engine_output() {
        if (engine_fd_ < 0) return;
        char buf[4096];
        for (;;) {
            ssize_t n = ::read(engine_fd_, buf, sizeof(buf));
            if (n > 0) {
                engine_buf_.append(buf, static_cast<std::size_t>(n));
                std::size_t pos;
                while ((pos = engine_buf_.find('\n')) != std::string::npos) {
                    std::string line = engine_buf_.substr(0, pos);
                    engine_buf_.erase(0, pos + 1);
                    log_line(line);
                }
                continue;
            }
            if (n == 0) {
                ::close(engine_fd_);
                engine_fd_ = -1;
            }
            break;
        }
    }

    void poll_loop() {
        struct pollfd fds[2];
        nfds_t nfds = 0;
        fds[nfds++] = {listen_fd_, POLLIN, 0};
        if (engine_fd_ >= 0) fds[nfds++] = {engine_fd_, POLLIN, 0};

        int rc = ::poll(fds, nfds, 250);
        if (rc <= 0) return;

        if (fds[0].revents & POLLIN) accept_client();
        if (nfds > 1 && (fds[1].revents & (POLLIN | POLLHUP | POLLERR))) read_engine_output();
    }

    void accept_client() {
        int fd = ::accept(listen_fd_, nullptr, nullptr);
        if (fd < 0) return;

        struct timeval tv {};
        tv.tv_sec = 3;
        ::setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));

        std::string data;
        char buf[4096];
        bool too_large = false;
        for (;;) {
            ssize_t n = ::read(fd, buf, sizeof(buf));
            if (n > 0) {
                data.append(buf, static_cast<std::size_t>(n));
                if (data.size() > kMaxRequest) {
                    too_large = true;
                    break;
                }
                if (data.find('\n') != std::string::npos) break;
                continue;
            }
            if (n < 0 && errno == EINTR) continue;
            break;
        }

        std::string response;
        if (too_large) {
            response = "ERROR: request too large\n";
        } else {
            auto newline = data.find('\n');
            std::string command = trim(newline == std::string::npos ? data : data.substr(0, newline));
            response = handle_command(command);
        }
        write_all(fd, response);
        ::close(fd);
    }

    std::string handle_command(const std::string &command) {
        if (command == "PING") return "PONG\n";

        if (command == "STATUS") return status_text();

        if (command.rfind("CONFIG ", 0) == 0) {
            std::string error;
            if (!apply_config(command.substr(7), error)) {
                return "ERROR: " + error + "\n";
            }
            return configured_ ? "configured\n" : "cleared\n";
        }

        if (command == "CLEAR_CONFIG") {
            clear_config();
            return "cleared\n";
        }

        if (command == "UP") {
            if (!configured_) {
                desired_up_ = false;
                registration_ = "needs_config";
                return "needs_config: configure Jio credentials in the dashboard\n";
            }
            desired_up_ = true;
            if (engine_pid_ <= 0) {
                start_engine();
                return "starting\n";
            }
            return "already up\n";
        }

        if (command == "DOWN") {
            desired_up_ = false;
            stop_engine();
            return "stopped\n";
        }

        if (command == "RESTART" || command == "RELOAD") {
            if (!configured_) {
                desired_up_ = false;
                registration_ = "needs_config";
                return "needs_config: configure Jio credentials in the dashboard\n";
            }
            desired_up_ = true;
            stop_engine();
            start_engine();
            return "restarting\n";
        }

        if (command == "LOGS" || command.rfind("LOGS ", 0) == 0) {
            std::size_t count = 80;
            if (command.size() > 5) {
                try { count = std::stoul(command.substr(5)); } catch (...) {}
            }
            if (count > ring_.size()) count = ring_.size();
            std::string out;
            for (std::size_t i = ring_.size() - count; i < ring_.size(); ++i) {
                out += ring_[i];
                out += '\n';
            }
            if (out.empty()) out = "(no engine logs yet)\n";
            return out;
        }

        if (command == "NETWORKS") return networks_text();

        if (command == "QUIT") {
            g_shutdown = 1;
            return "bye\n";
        }

        return "ERROR: unknown command\n";
    }

    std::string status_text() const {
        std::string out;
        out += "daemon: running\n";
        out += "engine: ";
        if (engine_pid_ > 0) out += "running (pid " + std::to_string(engine_pid_) + ")\n";
        else out += "stopped\n";
        out += "desired: " + std::string(desired_up_ ? "up" : "down") + "\n";
        out += "configured: " + std::string(configured_ ? "yes" : "no") + "\n";
        out += "registration: " + registration_ + "\n";
        out += "socket: " + socket_path_ + "\n";
        if (!last_line_.empty()) out += "last: " + last_line_ + "\n";
        return out;
    }

    bool apply_config(const std::string &encoded, std::string &error) {
        std::string raw;
        if (!base64_decode(encoded, raw)) {
            error = "invalid base64";
            return false;
        }

        std::map<std::string, std::string> next;
        std::istringstream stream(raw);
        std::string line;
        while (std::getline(stream, line)) {
            if (!line.empty() && line.back() == '\r') line.pop_back();
            line = trim(line);
            if (line.empty() || line[0] == '#') continue;
            auto eq = line.find('=');
            if (eq == std::string::npos) {
                error = "malformed config line";
                return false;
            }
            std::string key = trim(line.substr(0, eq));
            std::string value = trim(line.substr(eq + 1));
            if (!allowed_config_key(key)) {
                error = "unsupported config key: " + key;
                return false;
            }
            next[key] = value;
        }

        if (next["PUBLIC_ID"].empty() || next["SIP_PASSWORD"].empty()) {
            error = "PUBLIC_ID and SIP_PASSWORD are required";
            return false;
        }

        config_ = std::move(next);
        configured_ = true;
        std::cout << "[jio-sipd] configuration applied (" << config_.size()
                  << " keys)\n";

        if (desired_up_) {
            stop_engine();
            start_engine();
        } else if (engine_pid_ <= 0) {
            registration_ = "stopped";
        }
        return true;
    }

    void clear_config() {
        stop_engine();
        config_.clear();
        configured_ = false;
        desired_up_ = false;
        registration_ = "needs_config";
        std::cout << "[jio-sipd] configuration cleared\n";
    }

    std::string networks_text() const {
        struct ifaddrs *interfaces = nullptr;
        if (::getifaddrs(&interfaces) != 0) {
            return "ERROR: getifaddrs failed\n";
        }

        std::string out;
        for (struct ifaddrs *entry = interfaces; entry; entry = entry->ifa_next) {
            if (!entry->ifa_addr) continue;
            int family = entry->ifa_addr->sa_family;
            if (family != AF_INET && family != AF_INET6) continue;

            char host[NI_MAXHOST] = {0};
            socklen_t len = (family == AF_INET)
                                ? sizeof(sockaddr_in)
                                : sizeof(sockaddr_in6);
            if (::getnameinfo(entry->ifa_addr, len, host, sizeof(host),
                              nullptr, 0, NI_NUMERICHOST) != 0) {
                continue;
            }

            std::string flags;
            auto add_flag = [&flags](const char *name) {
                if (!flags.empty()) flags += ",";
                flags += name;
            };
            if (entry->ifa_flags & IFF_UP) add_flag("up");
            if (entry->ifa_flags & IFF_LOOPBACK) add_flag("loopback");
            if (entry->ifa_flags & IFF_POINTOPOINT) add_flag("pointopoint");
            if (entry->ifa_flags & IFF_MULTICAST) add_flag("multicast");

            out += entry->ifa_name;
            out += "|";
            out += (family == AF_INET) ? "ipv4" : "ipv6";
            out += "|";
            out += host;
            out += "|";
            out += flags;
            out += "\n";
        }
        ::freeifaddrs(interfaces);
        if (out.empty()) out = "(no interfaces)\n";
        return out;
    }

    bool start_engine() {
        if (engine_pid_ > 0) return true;
        if (!configured_) {
            registration_ = "needs_config";
            return false;
        }

        int p[2];
        if (::pipe(p) != 0) {
            std::perror("pipe");
            schedule_restart();
            return false;
        }
        ::fcntl(p[0], F_SETFL, ::fcntl(p[0], F_GETFL, 0) | O_NONBLOCK);

        pid_t pid = ::fork();
        if (pid < 0) {
            std::perror("fork");
            ::close(p[0]);
            ::close(p[1]);
            schedule_restart();
            return false;
        }
        if (pid == 0) {
            ::dup2(p[1], STDOUT_FILENO);
            ::dup2(p[1], STDERR_FILENO);
            ::close(p[0]);
            ::close(p[1]);
            /* Do not leak the control socket/listener (or any accepted client
             * fd) into the engine. Otherwise a command that starts the engine
             * leaves the caller waiting for EOF until the engine exits. */
            long max_fd = ::sysconf(_SC_OPEN_MAX);
            if (max_fd < 0 || max_fd > 65536) max_fd = 65536;
            for (long fd = 3; fd < max_fd; ++fd) ::close((int)fd);
            apply_engine_env(config_);
            ::execl("/proc/self/exe", "jio-sip", "engine", (char *)nullptr);
            std::perror("exec engine");
            ::_exit(127);
        }

        ::close(p[1]);
        engine_fd_ = p[0];
        engine_pid_ = pid;
        engine_buf_.clear();
        registration_ = "starting";
        next_restart_ = 0;
        std::cout << "[jio-sipd] started engine pid " << pid << "\n";
        return true;
    }

    void stop_engine() {
        if (engine_pid_ <= 0) {
            if (engine_fd_ >= 0) { ::close(engine_fd_); engine_fd_ = -1; }
            registration_ = configured_ ? "stopped" : "needs_config";
            return;
        }

        pid_t pid = engine_pid_;
        ::kill(pid, SIGTERM);
        for (int i = 0; i < 50; ++i) {
            int status = 0;
            pid_t r = ::waitpid(pid, &status, WNOHANG);
            if (r == pid) {
                engine_pid_ = -1;
                if (engine_fd_ >= 0) { ::close(engine_fd_); engine_fd_ = -1; }
                registration_ = configured_ ? "stopped" : "needs_config";
                std::cout << "[jio-sipd] engine stopped\n";
                return;
            }
            std::this_thread::sleep_for(std::chrono::milliseconds(100));
        }

        ::kill(pid, SIGKILL);
        ::waitpid(pid, nullptr, 0);
        engine_pid_ = -1;
        if (engine_fd_ >= 0) { ::close(engine_fd_); engine_fd_ = -1; }
        registration_ = configured_ ? "stopped" : "needs_config";
        std::cout << "[jio-sipd] engine killed\n";
    }

    void reap_engine() {
        if (engine_pid_ <= 0) return;
        int status = 0;
        pid_t r = ::waitpid(engine_pid_, &status, WNOHANG);
        if (r != engine_pid_) return;

        read_engine_output();
        std::cout << "[jio-sipd] engine exited (status " << status << ")\n";
        engine_pid_ = -1;
        if (engine_fd_ >= 0) { ::close(engine_fd_); engine_fd_ = -1; }
        engine_buf_.clear();
        registration_ = "stopped";

        if (desired_up_ && !g_shutdown) {
            schedule_restart();
        }
    }

    void schedule_restart() {
        next_restart_ = std::chrono::duration_cast<std::chrono::milliseconds>(
                            std::chrono::steady_clock::now().time_since_epoch())
                            .count() +
                        backoff_ms_;
        backoff_ms_ = std::min<long long>(backoff_ms_ * 2, 30000);
    }

    void maybe_restart() {
        if (!desired_up_ || !configured_ || engine_pid_ > 0 || g_shutdown) return;
        long long now = std::chrono::duration_cast<std::chrono::milliseconds>(
                            std::chrono::steady_clock::now().time_since_epoch())
                            .count();
        if (now >= next_restart_) start_engine();
    }

    std::string socket_path_;
    int listen_fd_ = -1;
    int engine_fd_ = -1;
    pid_t engine_pid_ = -1;
    bool desired_up_ = false;
    bool configured_ = false;
    std::map<std::string, std::string> config_;
    std::string registration_ = "needs_config";
    std::string engine_buf_;
    std::string last_line_;
    std::deque<std::string> ring_;
    long long next_restart_ = 0;
    long long backoff_ms_ = 1000;
};

int daemon_main(int argc, char **argv) {
    std::string socket_path = default_socket_path();

    for (int i = 1; i < argc; ++i) {
        std::string arg = argv[i];
        if (arg == "--socket" && i + 1 < argc) socket_path = argv[++i];
        else if (arg == "--help" || arg == "-h") {
            std::cout << "Usage: jio-sipd [--socket PATH]\n";
            return 0;
        }
    }

    Daemon daemon(socket_path);
    return daemon.run();
}

void print_help() {
    std::cout
        << "jio-sip " << kVersion << "\n\n"
        << "Usage:\n"
        << "  jio-sip up                   Start the SIP engine\n"
        << "  jio-sip down                 Stop the SIP engine\n"
        << "  jio-sip restart              Restart the SIP engine\n"
        << "  jio-sip reload               Apply the current backend config\n"
        << "  jio-sip status               Show daemon/engine/registration state\n"
        << "  jio-sip networks             List host network interfaces\n"
        << "  jio-sip logs [N]             Show the last N engine log lines\n"
        << "  jio-sip daemon               Run the daemon in the foreground\n"
        << "  jio-sip version              Show version\n\n"
        << "Environment:\n"
        << "  JIO_SIP_SOCKET=/run/jio-sip/control.sock\n\n"
        << "Credentials are managed by the Vani backend, not this daemon.\n";
}

int cli_main(int argc, char **argv) {
    std::string socket_path = default_socket_path();

    std::vector<std::string> args;
    for (int i = 1; i < argc; ++i) args.emplace_back(argv[i]);

    std::string cmd = args.empty() ? "status" : args[0];
    std::size_t argi = 1;

    while (argi < args.size()) {
        if (args[argi] == "--socket" && argi + 1 < args.size()) {
            socket_path = args[argi + 1];
            argi += 2;
        } else {
            break;
        }
    }

    if (cmd == "--help" || cmd == "-h" || cmd == "help") { print_help(); return 0; }
    if (cmd == "version") { std::cout << "jio-sip " << kVersion << "\n"; return 0; }
    if (cmd == "daemon") return daemon_main(argc - 1, argv + 1);

    if (cmd == "up" || cmd == "down" || cmd == "restart" || cmd == "reload" ||
        cmd == "status" || cmd == "networks") {
        std::string command = cmd;
        if (command == "restart" || command == "reload") command = "RESTART";
        else if (command == "up") command = "UP";
        else if (command == "down") command = "DOWN";
        else if (command == "status") command = "STATUS";
        else command = "NETWORKS";
        std::string response = request(socket_path, command);
        std::cout << response;
        if (response.rfind("ERROR:", 0) == 0) return 1;
        return 0;
    }

    if (cmd == "logs") {
        std::size_t n = 80;
        if (argi < args.size()) {
            try { n = std::stoul(args[argi]); } catch (...) {}
        }
        std::string response = request(socket_path, "LOGS " + std::to_string(n));
        std::cout << response;
        if (response.rfind("ERROR:", 0) == 0) return 1;
        return 0;
    }

    std::cerr << "unknown command: " << cmd << "\n";
    print_help();
    return 1;
}

} // namespace

int main(int argc, char **argv) {
    std::cout.setf(std::ios::unitbuf);
    std::cerr.setf(std::ios::unitbuf);

    std::string self = argc > 0 ? base_name(argv[0]) : "jio-sip";

    if (argc > 1 && std::string(argv[1]) == "engine") {
        return engine_main(argc, argv);
    }
    if (self == "jio-sipd") {
        return daemon_main(argc, argv);
    }
    return cli_main(argc, argv);
}
