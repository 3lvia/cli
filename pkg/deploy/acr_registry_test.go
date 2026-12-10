package deploy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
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

func TestACRRegistryTagManifest(t *testing.T) {
	t.Parallel()

	const manifest = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json"}`

	var (
		scopes   []string
		put      string
		mismatch atomic.Bool
	)

	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/oauth2/token":
			if err := request.ParseForm(); err != nil {
				t.Error(err)
			}

			scopes = append(scopes, request.PostForm.Get("scope"))

			if _, err := writer.Write([]byte(`{"access_token":"push-token"}`)); err != nil {
				t.Error(err)
			}
		case request.Method == http.MethodGet && request.URL.Path == "/v2/core/demo-api/manifests/"+markerDigest("a"):
			writer.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")

			if _, err := writer.Write([]byte(manifest)); err != nil {
				t.Error(err)
			}
		case request.Method == http.MethodPut && request.URL.Path == "/v2/core/demo-api/manifests/marker":
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Error(err)
			}

			put = request.Header.Get("Content-Type") + "|" + string(body)

			if mismatch.Load() {
				writer.Header().Set("Docker-Content-Digest", markerDigest("b"))
			} else {
				writer.Header().Set("Docker-Content-Digest", markerDigest("a"))
			}

			writer.WriteHeader(http.StatusCreated)
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	registry := newACRRegistryClient("refresh-secret")
	registry.baseURL = server.URL
	registry.client = server.Client()

	if err := registry.tagManifest(t.Context(), "core/demo-api", markerDigest("a"), "marker"); err != nil {
		t.Fatal(err)
	}

	if put != "application/vnd.oci.image.index.v1+json|"+manifest {
		t.Fatalf("manifest was not copied byte for byte: %q", put)
	}

	if !slices.Equal(scopes, []string{"repository:core/demo-api:pull,push"}) {
		t.Fatalf("unexpected token scopes %v", scopes)
	}

	mismatch.Store(true)

	if err := registry.tagManifest(t.Context(), "core/demo-api", markerDigest("a"), "marker"); err == nil {
		t.Fatal("a digest mismatch after the write must fail")
	}

	if err := registry.tagManifest(t.Context(), "core/demo-api", "sha256:bad", "marker"); err == nil {
		t.Fatal("an invalid digest must be rejected")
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
