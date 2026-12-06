# jio-sipd

Backend-managed JioFiber SIP B2BUA. This directory is the SIP engine used by
Vani; it is **not** provisioned directly.

- `jio-sipd` owns the pjsua engine, restarts it, serves a Unix control socket.
- Credentials and runtime config are pushed by the Vani backend with the
  `CONFIG` command. The daemon keeps them in memory and passes them to the
  engine as environment variables. It never writes credentials to disk and
  never runs an OTP prompt.
- The engine listens for the internal media server (and optionally softphones)
  on UDP 5061, and registers the Jio line over SIP/TLS to the router.

## Build

Docker (used by the root compose file):

```bash
docker build -t vani-sipd:local .
```

Native Ubuntu:

```bash
make deps
make -j"$(nproc)"
sudo make install
```

The native build downloads pjproject 2.15.1, applies the Jio AMR patch, and
links it statically.

## Run

```bash
jio-sipd --socket /run/jio-sip/control.sock
```

The daemon creates the socket (mode 0600) and waits for configuration.

## Control protocol

One command per connection, newline terminated, plain text reply:

| Command | Meaning |
|---|---|
| `STATUS` | daemon/engine/registration/configured state |
| `CONFIG <base64>` | apply env-style runtime config (`KEY=VALUE` lines, base64) |
| `CLEAR_CONFIG` | forget credentials and stop the engine |
| `UP` / `DOWN` | desired engine state |
| `RESTART` / `RELOAD` | restart the engine with the current config |
| `LOGS [N]` | tail the in-memory engine log ring |
| `NETWORKS` | host interfaces (`name\|family\|address\|flags`) |
| `PING`, `QUIT` | health / shutdown |

The `CONFIG` payload accepts only the known engine keys (`PUBLIC_ID`,
`SIP_AUTH_USER`, `SIP_PASSWORD`, `SIP_REALM`, `PROXY_HOST`, `PROXY_PORT`,
`DNS_SERVERS`, `HOSTNAME_OVERRIDE`, `UUID`, `USER_AGENT`, `LOCAL_PORT`,
`LOCAL_BIND`, `LOCAL_USER`, `LOCAL_PASSWORD`, `LOCAL_REALM`, `UP_REG_*`,
`KEEPALIVE`, `LOG_LEVEL`, `DEST_TO_UPSTREAM_TMPL`, `DEST_TO_LOCAL`,
`ENABLE_IDENTITY_HDRS`).

`LOCAL_BIND` defaults to `127.0.0.1`. Setting it to `0.0.0.0` exposes the SIP
listener; the engine refuses that unless `LOCAL_USER`/`LOCAL_PASSWORD` are set.

## Networking

- The daemon/engine uses host networking so SIP and RTP are reachable directly.
- SDP and Contact headers are rewritten per destination using the kernel
  routing table, so `127.0.0.1` (internal media), a LAN softphone, and a
  Tailscale softphone each get the correct advertised address.
- Incoming calls from Jio carry `X-Jio-Caller-ID` and
  `P-Asserted-Identity` toward the local media endpoint.
- `DEST_TO_LOCAL` points inbound calls at the Vani media server.

## Credits

Thanks to these projects for prior work and reference material on JioFiber SIP
bridging:

- [sidhantjohnaind/sipserver](https://github.com/sidhantjohnaind/sipserver)
- [sivatheja10/jiofiber-bridge](https://github.com/sivatheja10/jiofiber-bridge)

## License

MIT for the original code. pjproject is GPLv2; a compiled binary linking it is
a GPLv2 combined work.
