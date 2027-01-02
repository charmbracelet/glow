package main

import (
	"errors"
	"net/http"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadmeURLRepositorySuffixes(t *testing.T) {
	var requested string
	transport := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requested = r.URL.String()
		return nil, errors.New("offline")
	})
	t.Cleanup(func() { http.DefaultTransport = transport })

	const (
		github = "https://api.github.com/repos/owner/repo/readme"
		gitlab = "https://gitlab.com/api/v4/projects/owner%2Frepo"
	)
	for path, want := range map[string]string{
		"github.com/owner/repo/":             github,
		"github.com/owner/repo.git":          github,
		"https://github.com/owner/repo.git/": github,
		"github://owner/repo.git":            github,
		"gitlab.com/owner/repo/":             gitlab,
		"https://gitlab.com/owner/repo.git":  gitlab,
	} {
		t.Run(path, func(t *testing.T) {
			requested = ""
			_, _ = readmeURL(path) // the request fails; only its URL matters
			if requested != want {
				t.Errorf("requested %q, want %q", requested, want)
			}
		})
	}
}
