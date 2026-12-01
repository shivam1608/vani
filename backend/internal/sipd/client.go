package sipd

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	Path    string
	Timeout time.Duration
}

func New(path string) *Client {
	return &Client{Path: path, Timeout: 15 * time.Second}
}

func (c *Client) Do(ctx context.Context, command string) (string, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "unix", c.Path)
	if err != nil {
		return "", fmt.Errorf("jio-sipd unavailable: %w", err)
	}
	defer conn.Close()

	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	if _, err := io.WriteString(conn, command+"\n"); err != nil {
		return "", err
	}
	data, err := io.ReadAll(conn)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

type Status struct {
	Online       bool   `json:"online"`
	Daemon       string `json:"daemon"`
	Engine       string `json:"engine"`
	EnginePID    int    `json:"engine_pid"`
	Desired      string `json:"desired"`
	Configured   string `json:"configured"`
	Registration string `json:"registration"`
	Socket       string `json:"socket"`
	Last         string `json:"last"`
	Raw          string `json:"-"`
}

func (c *Client) Status(ctx context.Context) (Status, error) {
	raw, err := c.Do(ctx, "STATUS")
	if err != nil {
		return Status{Online: false, Registration: "offline"}, err
	}
	return ParseStatus(raw), nil
}

func ParseStatus(raw string) Status {
	st := Status{Online: true, Raw: raw}
	for _, line := range strings.Split(raw, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch key {
		case "daemon":
			st.Daemon = value
		case "engine":
			st.Engine = value
			if strings.HasPrefix(value, "running") {
				if i := strings.Index(value, "pid "); i >= 0 {
					pid := strings.TrimRight(value[i+4:], ")")
					st.EnginePID, _ = strconv.Atoi(pid)
				}
			}
		case "desired":
			st.Desired = value
		case "configured":
			st.Configured = value
		case "registration":
			st.Registration = value
		case "socket":
			st.Socket = value
		case "last":
			st.Last = value
		}
	}
	return st
}

func (c *Client) Configure(ctx context.Context, env map[string]string) error {
	keys := make([]string, 0, len(env))
	for k, v := range env {
		if strings.ContainsAny(k, "=\n\r") {
			return fmt.Errorf("invalid config key %q", k)
		}
		if strings.ContainsAny(v, "\n\r") {
			return fmt.Errorf("config value for %s contains a newline", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var raw strings.Builder
	for _, k := range keys {
		raw.WriteString(k)
		raw.WriteString("=")
		raw.WriteString(env[k])
		raw.WriteString("\n")
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(raw.String()))
	resp, err := c.Do(ctx, "CONFIG "+encoded)
	if err != nil {
		return err
	}
	if strings.HasPrefix(resp, "ERROR:") {
		return fmt.Errorf("%s", strings.TrimSpace(strings.TrimPrefix(resp, "ERROR:")))
	}
	if !strings.HasPrefix(resp, "configured") {
		return fmt.Errorf("unexpected config response: %s", strings.TrimSpace(resp))
	}
	return nil
}

func (c *Client) ClearConfig(ctx context.Context) error {
	_, err := c.Do(ctx, "CLEAR_CONFIG")
	return err
}

func (c *Client) Up(ctx context.Context) (string, error) {
	return c.Do(ctx, "UP")
}

func (c *Client) Down(ctx context.Context) (string, error) {
	return c.Do(ctx, "DOWN")
}

func (c *Client) Restart(ctx context.Context) (string, error) {
	return c.Do(ctx, "RESTART")
}

func (c *Client) Reload(ctx context.Context) (string, error) {
	return c.Do(ctx, "RELOAD")
}

func (c *Client) Logs(ctx context.Context, lines int) (string, error) {
	if lines <= 0 {
		lines = 100
	}
	return c.Do(ctx, fmt.Sprintf("LOGS %d", lines))
}

type Network struct {
	Name    string `json:"name"`
	Family  string `json:"family"`
	Address string `json:"address"`
	Flags   string `json:"flags"`
	IsUp    bool   `json:"is_up"`
	Loopback bool  `json:"loopback"`
}

func (c *Client) Networks(ctx context.Context) ([]Network, error) {
	raw, err := c.Do(ctx, "NETWORKS")
	if err != nil {
		return nil, err
	}
	var out []Network
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 4 {
			continue
		}
		flags := parts[3]
		out = append(out, Network{
			Name:     parts[0],
			Family:   parts[1],
			Address:  parts[2],
			Flags:    flags,
			IsUp:     strings.Contains(flags, "up"),
			Loopback: strings.Contains(flags, "loopback"),
		})
	}
	return out, nil
}
