package deploy

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestACRRegistryManifestDigest(t *testing.T) {
	t.Parallel()

	var exchanges atomic.Int32

	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/oauth2/token" && request.Method == http.MethodPost:
			exchanges.Add(1)

			if err := request.ParseForm(); err != nil {
				t.Error(err)
			}

			if request.PostForm.Get("grant_type") != "refresh_token" ||
				request.PostForm.Get("refresh_token") != "refresh-secret" ||
				request.PostForm.Get("scope") != "repository:core/demo-api:pull" {
				t.Errorf("unexpected token request %v", request.PostForm)
			}

			if _, err := writer.Write([]byte(`{"access_token":"pull-token"}`)); err != nil {
				t.Error(err)
			}
		case request.Header.Get("Authorization") != "Bearer pull-token":
			writer.WriteHeader(http.StatusUnauthorized)
		case request.Method == http.MethodHead && request.URL.Path == "/v2/core/demo-api/manifests/current":
			if !strings.Contains(request.Header.Get("Accept"), "application/vnd.oci.image.index.v1+json") {
				t.Error("manifest lists must be accepted")
			}

			writer.Header().Set("Docker-Content-Digest", markerDigest("a"))
		case request.Method == http.MethodHead:
			writer.WriteHeader(http.StatusNotFound)
		default:
			writer.WriteHeader(http.StatusTeapot)
		}
	}))
	defer server.Close()

	registry := newACRRegistryClient("refresh-secret")
	registry.baseURL = server.URL
	registry.client = server.Client()

	digest, found, err := registry.manifestDigest(t.Context(), "core/demo-api", "current")
	if err != nil || !found || digest != markerDigest("a") {
		t.Fatalf("got %q, %v, %v", digest, found, err)
	}

	if _, found, err = registry.manifestDigest(t.Context(), "core/demo-api", "missing"); err != nil || found {
		t.Fatalf("missing tag: found %v, error %v", found, err)
	}

	if exchanges.Load() != 1 {
		t.Fatalf("expected one cached token exchange, got %d", exchanges.Load())
	}

	if _, _, err = registry.manifestDigest(t.Context(), "core/../x", "current"); err == nil {
		t.Fatal("path traversal in repository must be rejected")
	}
}

func TestACRRegistryErrorsDoNotExposeToken(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()

	registry := newACRRegistryClient("refresh-secret")
	registry.baseURL = server.URL
	registry.client = server.Client()

	_, _, err := registry.manifestDigest(t.Context(), "core/demo-api", "current")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("expected token exchange failure without secrets, got %v", err)
	}
}
