//go:build go1.24
// +build go1.24

package tus

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPostQuantumTLSUpload(t *testing.T) {
	// Older Go releases use the main module's go directive to default this setting.
	t.Setenv("GODEBUG", "tlsmlkem=1")

	const payload = "post-quantum upload"
	for _, tc := range []struct {
		name    string
		version uint16
		group   tls.CurveID
		wantErr bool
	}{
		{name: "hybrid TLS 1.3", version: tls.VersionTLS13, group: tls.X25519MLKEM768},
		{name: "classical TLS 1.3", version: tls.VersionTLS13, group: tls.X25519, wantErr: true},
		{name: "TLS 1.2", version: tls.VersionTLS12, group: tls.X25519, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPost:
					w.Header().Set("Location", "/files/1")
					w.WriteHeader(http.StatusCreated)
				case http.MethodPatch:
					body, err := io.ReadAll(r.Body)
					if err != nil || string(body) != payload {
						t.Errorf("upload body = %q, error = %v", body, err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					w.Header().Set("Upload-Offset", strconv.Itoa(len(body)))
					w.WriteHeader(http.StatusNoContent)
				default:
					w.WriteHeader(http.StatusMethodNotAllowed)
				}
			}))
			server.TLS = &tls.Config{
				MinVersion:       tc.version,
				MaxVersion:       tc.version,
				CurvePreferences: []tls.CurveID{tc.group},
			}
			server.StartTLS()
			defer server.Close()

			config := DefaultConfig()
			config.RequirePostQuantumTLS = true
			config.HttpClient = server.Client()
			baseTLS := server.Client().Transport.(*http.Transport).TLSClientConfig
			baseTLS.CurvePreferences = []tls.CurveID{tls.X25519}

			client, err := NewClient(server.URL+"/files", config)
			require.NoError(t, err)
			defer client.CloseIdleConnections()
			upload := NewUploadFromBytes([]byte(payload))
			uploader, err := client.CreateUpload(upload)
			if tc.wantErr {
				require.Error(t, err)
				config.RequirePostQuantumTLS = false
				compatibleClient, err := NewClient(server.URL+"/files", config)
				require.NoError(t, err)
				_, err = compatibleClient.CreateUpload(upload)
				require.NoError(t, err)
				return
			}
			require.NoError(t, err)
			require.NoError(t, uploader.Upload())
			require.True(t, upload.Finished())
			require.Equal(t, []tls.CurveID{tls.X25519}, baseTLS.CurvePreferences)
		})
	}
}

func TestPostQuantumTLSRejectsHTTP(t *testing.T) {
	t.Setenv("GODEBUG", "tlsmlkem=1")

	const httpURL = "http://127.0.0.1:1/files/1"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", httpURL)
		if r.URL.Path == "/redirect" {
			w.WriteHeader(http.StatusSeeOther)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	config := DefaultConfig()
	config.RequirePostQuantumTLS = true
	config.HttpClient = server.Client()

	for _, endpoint := range []string{httpURL, server.URL + "/redirect", server.URL + "/files"} {
		client, err := NewClient(endpoint, config)
		require.NoError(t, err)
		defer client.CloseIdleConnections()
		uploader, err := client.CreateUpload(NewUploadFromBytes([]byte("upload")))
		if err == nil {
			err = uploader.Upload()
		}
		require.Error(t, err)
		require.Contains(t, err.Error(), "post-quantum TLS requires HTTPS", endpoint)
	}
}

func TestPostQuantumTLSKeepsHTTP2Setting(t *testing.T) {
	t.Setenv("GODEBUG", "tlsmlkem=1")

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())

	for _, tc := range []struct {
		name      string
		transport *http.Transport
		wantProto string
	}{
		{name: "empty transport", transport: &http.Transport{}, wantProto: "HTTP/2.0"},
		{
			name:      "HTTP/2 disabled",
			transport: &http.Transport{TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}},
			wantProto: "HTTP/1.1",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := DefaultConfig()
			config.RequirePostQuantumTLS = true
			config.HttpClient = &http.Client{Transport: tc.transport}
			client, err := NewClient(server.URL, config)
			require.NoError(t, err)
			defer client.CloseIdleConnections()
			client.client.Transport.(postQuantumTransport).TLSClientConfig.RootCAs = roots

			req, err := http.NewRequest(http.MethodGet, server.URL, nil)
			require.NoError(t, err)
			res, err := client.Do(req)
			require.NoError(t, err)
			res.Body.Close()
			require.Equal(t, tc.wantProto, res.Proto)
		})
	}
}

func TestPostQuantumTLSVerifiesCertificate(t *testing.T) {
	t.Setenv("GODEBUG", "tlsmlkem=1")

	server := httptest.NewTLSServer(nil)
	defer server.Close()

	config := DefaultConfig()
	config.RequirePostQuantumTLS = true
	config.HttpClient = &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: x509.NewCertPool()},
	}}
	client, err := NewClient(server.URL, config)
	require.NoError(t, err)
	_, err = client.CreateUpload(NewUploadFromBytes([]byte("upload")))
	var unknownAuthority x509.UnknownAuthorityError
	require.True(t, errors.As(err, &unknownAuthority), "expected an untrusted certificate error, got %v", err)
}
