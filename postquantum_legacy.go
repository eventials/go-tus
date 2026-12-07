//go:build !go1.24
// +build !go1.24

package tus

import (
	"errors"
	"net/http"
)

func newPostQuantumHTTPClient(*http.Client) (*http.Client, error) {
	return nil, errors.New("tus: post-quantum TLS requires Go 1.24 or newer")
}
