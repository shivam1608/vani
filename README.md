# Vani

Self-hosted JioFiber SIP bridge with a Twilio-compatible voice API.

Vani turns a JioFiber line into a programmable SIP endpoint. The project combines
a native SIP B2BUA, a Go control plane, and a dashboard for provisioning,
networking, calls, and routing.

## Goals

- One-time OTP provisioning against the Jio router
- A native SIP B2BUA for Jio IMS registration and AMR bridging
- A Go control plane with encrypted credentials and a web dashboard
- Twilio-compatible call APIs, webhooks, and Media Streams
- A single `docker compose up` deployment on the JioFiber LAN

## License

MIT
