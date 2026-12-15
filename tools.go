package aylmeri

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
)

// Execute runs one already-authorized typed tool and returns the raw
// artifact bytes plus observations parsed deterministically from them.
// Callers must go through Kernel.Authorize first; the runner does.
func Execute(ctx context.Context, s *Scope, store *Store, a Action) ([]byte, []Observation, error) {
	timeout := time.Duration(s.Budgets.ToolTimeoutMS) * time.Millisecond
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	subject := net.JoinHostPort(a.Target, strconv.Itoa(a.Port))

	switch a.Tool {
	case "lab_inventory":
		raw := []byte(fmt.Sprintf("scope=%s\ntargets=%s\nports=%v\ntools=%s\n",
			s.Name, strings.Join(s.Targets, ","), s.Ports, strings.Join(s.Tools, ",")))
		ports := make([]string, len(s.Ports))
		for i, p := range s.Ports {
			ports[i] = strconv.Itoa(p)
		}
		return raw, []Observation{{Kind: "inventory", Subject: s.Name, Fields: map[string]string{
			"targets": strings.Join(s.Targets, ","),
			"ports":   strings.Join(ports, ","),
			"tools":   strings.Join(s.Tools, ","),
		}}}, nil

	case "read_evidence":
		raw, err := store.ReadArtifact(a.Evidence)
		if err != nil {
			return nil, nil, err
		}
		if int64(len(raw)) > s.Budgets.MaxOutputBytes {
			raw = raw[:s.Budgets.MaxOutputBytes]
		}
		return raw, []Observation{{Kind: "evidence", Subject: a.Evidence,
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
		raw, _ := io.ReadAll(io.LimitReader(conn, s.Budgets.MaxOutputBytes))
		return raw, []Observation{{Kind: "tcp", Subject: subject, Fields: map[string]string{
			"state": "open", "banner": printable(string(raw)),
		}}}, nil

	case "http_get":
		path := a.Path
		if path == "" {
			path = "/"
		}
		client := &http.Client{
			Timeout: timeout,
			// Never honor HTTP_PROXY: a proxy is an unauthorized target
			// and could fetch something the kernel never approved.
			Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
			// A redirect is a new target the kernel never authorized.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			"http://"+subject+path, nil)
		if err != nil {
			return nil, nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, s.Budgets.MaxOutputBytes))
		if err != nil {
			return nil, nil, err
		}
		raw := append([]byte(fmt.Sprintf("%s %s\n", resp.Proto, resp.Status)), body...)
		if int64(len(raw)) > s.Budgets.MaxOutputBytes {
			raw = raw[:s.Budgets.MaxOutputBytes]
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			return raw, nil, fmt.Errorf("redirect denied: %s to %q",
				resp.Status, resp.Header.Get("Location"))
		}
		return raw, []Observation{{Kind: "http", Subject: subject + path,
			Fields: map[string]string{
				"status": strconv.Itoa(resp.StatusCode),
				"server": printable(resp.Header.Get("Server")),
			}}}, nil

	case "tls_certificate":
		d := net.Dialer{Timeout: timeout}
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
		return raw, []Observation{{Kind: "tls", Subject: subject, Fields: map[string]string{
			"tls_subject": c.Subject.String(),
			"tls_issuer":  c.Issuer.String(),
			"not_after":   c.NotAfter.Format(time.RFC3339),
		}}}, nil
	}
	return nil, nil, fmt.Errorf("unknown tool %q", a.Tool)
}

// printable keeps hostile bytes from smuggling terminal escapes or
// fake structure into observations. The raw artifact keeps everything.
func printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
	return strings.TrimSpace(s)
}
