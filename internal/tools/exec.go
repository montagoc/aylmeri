// Package tools runs the built-in typed tools. A tool only ever runs
// after the scope validator has authorized the exact action; the task
// loop guarantees that order.
package tools

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/montagoc/aylmeri/internal/action"
)

// Env is everything a tool may know about its surroundings: limits, a
// read-only summary of the scope, and a way to read recorded evidence.
type Env struct {
	Timeout        time.Duration
	MaxOutputBytes int64
	ScopeName      string
	Targets        []string
	Ports          []int
	Tools          []string
	ReadEvidence   func(id string) ([]byte, error)
}

// Execute runs one already-authorized tool and returns the raw bytes it
// collected plus observations parsed deterministically from them.
func Execute(ctx context.Context, env Env, a action.Action) ([]byte, []action.Observation, error) {
	ctx, cancel := context.WithTimeout(ctx, env.Timeout)
	defer cancel()
	subject := net.JoinHostPort(a.Target, strconv.Itoa(a.Port))

	switch action.Canonical(a.Tool) {
	case "scope_summary":
		raw := []byte(fmt.Sprintf("scope=%s\ntargets=%s\nports=%v\ntools=%s\n",
			env.ScopeName, strings.Join(env.Targets, ","), env.Ports, strings.Join(env.Tools, ",")))
		ports := make([]string, len(env.Ports))
		for i, p := range env.Ports {
			ports[i] = strconv.Itoa(p)
		}
		return raw, []action.Observation{{Kind: "inventory", Subject: env.ScopeName, Fields: map[string]string{
			"targets": strings.Join(env.Targets, ","),
			"ports":   strings.Join(ports, ","),
			"tools":   strings.Join(env.Tools, ","),
		}}}, nil

	case "read_evidence":
		if env.ReadEvidence == nil {
			return nil, nil, fmt.Errorf("no evidence is available to read")
		}
		raw, err := env.ReadEvidence(a.Evidence)
		if err != nil {
			return nil, nil, err
		}
		if int64(len(raw)) > env.MaxOutputBytes {
			raw = raw[:env.MaxOutputBytes]
		}
		return raw, []action.Observation{{Kind: "evidence", Subject: a.Evidence,
			Fields: map[string]string{"bytes": strconv.Itoa(len(raw))}}}, nil

	case "tcp_connect":
		var d net.Dialer
		conn, err := d.DialContext(ctx, "tcp", subject)
		if err != nil {
			return nil, nil, err
		}
		defer conn.Close()
		if deadline, ok := ctx.Deadline(); ok {
			_ = conn.SetReadDeadline(deadline)
		}
		raw, _ := io.ReadAll(io.LimitReader(conn, env.MaxOutputBytes))
		return raw, []action.Observation{{Kind: "tcp", Subject: subject, Fields: map[string]string{
			"state": "open", "banner": Printable(string(raw)),
		}}}, nil

	case "http_get":
		path := a.Path
		if path == "" {
			path = "/"
		}
		client := &http.Client{
			Timeout: env.Timeout,
			// Never honor HTTP_PROXY: a proxy is a destination nobody
			// authorized and could fetch something the scope never allowed.
			Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
			// A redirect is a new destination nobody authorized.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+subject+path, nil)
		if err != nil {
			return nil, nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, env.MaxOutputBytes))
		if err != nil {
			return nil, nil, err
		}
		raw := append([]byte(fmt.Sprintf("%s %s\n", resp.Proto, resp.Status)), body...)
		if int64(len(raw)) > env.MaxOutputBytes {
			raw = raw[:env.MaxOutputBytes]
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			return raw, nil, fmt.Errorf("redirect denied: %s to %q",
				resp.Status, resp.Header.Get("Location"))
		}
		return raw, []action.Observation{{Kind: "http", Subject: subject + path,
			Fields: map[string]string{
				"status": strconv.Itoa(resp.StatusCode),
				"server": Printable(resp.Header.Get("Server")),
			}}}, nil

	case "tls_certificate":
		d := net.Dialer{Timeout: env.Timeout}
		// Inspection only: the certificate is recorded, never trusted.
		conn, err := tls.DialWithDialer(&d, "tcp", subject,
			&tls.Config{InsecureSkipVerify: true}) //nolint:gosec // see above
		if err != nil {
			return nil, nil, err
		}
		defer conn.Close()
		certs := conn.ConnectionState().PeerCertificates
		if len(certs) == 0 {
			return nil, nil, fmt.Errorf("no peer certificate")
		}
		c := certs[0]
		raw := []byte(fmt.Sprintf("subject=%s\nissuer=%s\nnot_after=%s\ndns=%s\n",
			c.Subject, c.Issuer, c.NotAfter.Format(time.RFC3339),
			strings.Join(c.DNSNames, ",")))
		return raw, []action.Observation{{Kind: "tls", Subject: subject, Fields: map[string]string{
			"tls_subject": c.Subject.String(),
			"tls_issuer":  c.Issuer.String(),
			"not_after":   c.NotAfter.Format(time.RFC3339),
		}}}, nil
	}
	return nil, nil, fmt.Errorf("unknown tool %q", a.Tool)
}

// Printable keeps hostile bytes from smuggling terminal escapes or fake
// structure into observations. The raw artifact keeps everything.
func Printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
	return strings.TrimSpace(s)
}
