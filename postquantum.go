//go:build go1.24
// +build go1.24

package tus

import (
	"crypto/tls"
	"errors"
	"net/http"
	"slices"
)

func newPostQuantumHTTPClient(client *http.Client) (*http.Client, error) {
	baseTransport := client.Transport
	if baseTransport == nil {
		baseTransport = http.DefaultTransport
	}
	transport, ok := baseTransport.(*http.Transport)
	if !ok || transport == nil || transport.DialTLS != nil || transport.DialTLSContext != nil {
		return nil, errors.New("tus: post-quantum TLS requires a standard *http.Transport without a custom TLS dialer")
	}

	transport = transport.Clone()
	if len(transport.TLSNextProto) != 0 {
		return nil, errors.New("tus: post-quantum TLS does not support custom TLS protocol handlers")
	}
	if transport.TLSClientConfig == nil {
		transport.TLSClientConfig = &tls.Config{}
	}
	tlsConfig := transport.TLSClientConfig
	// Cloning a transport after net/http enabled HTTP/2 on it copies "h2" into the
	// ALPN list, but not the HTTP/2 support, which net/http only enables by
	// default on a transport without a TLS config.
	if slices.Contains(tlsConfig.NextProtos, "h2") {
		transport.ForceAttemptHTTP2 = true
	}
	if tlsConfig.MaxVersion != 0 && tlsConfig.MaxVersion < tls.VersionTLS13 {
		return nil, errors.New("tus: post-quantum TLS requires TLS 1.3, but the HTTP client's maximum TLS version is lower")
	}
	if tlsConfig.MinVersion < tls.VersionTLS13 {
		tlsConfig.MinVersion = tls.VersionTLS13
	}
	tlsConfig.CurvePreferences = []tls.CurveID{tls.X25519MLKEM768}

	protectedClient := *client
	protectedClient.Transport = postQuantumTransport{transport}
	return &protectedClient, nil
}

type postQuantumTransport struct {
	*http.Transport
}

func (t postQuantumTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Check every request, including redirects and upload URLs returned by the server.
	if req.URL.Scheme != "https" {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, errors.New("tus: post-quantum TLS requires HTTPS")
	}
	return t.Transport.RoundTrip(req)
}
