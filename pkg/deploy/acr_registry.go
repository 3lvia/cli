package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Read-only access to the registry over HTTP: starting an Azure CLI process per lookup costs seconds.
const registryManifestAccept = "application/vnd.oci.image.index.v1+json," +
	"application/vnd.oci.image.manifest.v1+json," +
	"application/vnd.docker.distribution.manifest.list.v2+json," +
	"application/vnd.docker.distribution.manifest.v2+json"

type manifestDigestReader interface {
	// manifestDigest returns the digest a tag points to, and false when the tag does not exist.
	manifestDigest(ctx context.Context, repository, tag string) (string, bool, error)
}

type acrRegistryClient struct {
	baseURL      string
	service      string
	refreshToken string
	client       *http.Client

	mutex  sync.Mutex
	tokens map[string]string
}

func newACRRegistryClient(refreshToken string) *acrRegistryClient {
	return &acrRegistryClient{
		baseURL:      "https://" + deployedRegistryHost,
		service:      deployedRegistryHost,
		refreshToken: refreshToken,
		client: &http.Client{
			Timeout:       30 * time.Second,
			Transport:     nil,
			Jar:           nil,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
		mutex:  sync.Mutex{},
		tokens: make(map[string]string),
	}
}

func (registry *acrRegistryClient) pullToken(ctx context.Context, repository string) (string, error) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()

	if token, exists := registry.tokens[repository]; exists {
		return token, nil
	}

	form := url.Values{
		"grant_type":    {"refresh_token"},
		"service":       {registry.service},
		"scope":         {"repository:" + repository + ":pull"},
		"refresh_token": {registry.refreshToken},
	}

	started := time.Now()
	token, err := registry.exchange(ctx, form)
	logTagTiming("ACR registry token exchange", started, err)

	if err != nil {
		return "", err
	}

	registry.tokens[repository] = token

	return token, nil
}

func (registry *acrRegistryClient) exchange(ctx context.Context, form url.Values) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, registry.baseURL+"/oauth2/token",
		strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New("could not create ACR token request")
	}

	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response, err := registry.client.Do(request)
	if err != nil {
		return "", errors.New("could not exchange ACR credentials for a registry token")
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ACR token exchange failed (HTTP %d)", response.StatusCode)
	}

	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1024*1024)).Decode(&token); err != nil ||
		token.AccessToken == "" || strings.ContainsAny(token.AccessToken, "\r\n") {
		return "", errors.New("ACR returned an invalid registry token")
	}

	return token.AccessToken, nil
}

func (registry *acrRegistryClient) manifestDigest(
	ctx context.Context, repository, tag string,
) (string, bool, error) {
	started := time.Now()
	digest, found, err := registry.headManifest(ctx, repository, tag)
	logTagTiming("ACR registry manifest lookup", started, err)

	return digest, found, err
}

func (registry *acrRegistryClient) headManifest(
	ctx context.Context, repository, tag string,
) (string, bool, error) {
	if strings.Contains(repository, "..") || strings.HasPrefix(repository, "/") || tag == "" {
		return "", false, fmt.Errorf("invalid ACR reference %s:%s", repository, tag)
	}

	token, err := registry.pullToken(ctx, repository)
	if err != nil {
		return "", false, err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodHead,
		registry.baseURL+"/v2/"+repository+"/manifests/"+url.PathEscape(tag), nil)
	if err != nil {
		return "", false, errors.New("could not create ACR manifest request")
	}

	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", registryManifestAccept)

	response, err := registry.client.Do(request)
	if err != nil {
		return "", false, fmt.Errorf("could not query ACR for %s:%s", repository, tag)
	}
	defer response.Body.Close()

	switch response.StatusCode {
	case http.StatusOK:
		return response.Header.Get("Docker-Content-Digest"), true, nil
	case http.StatusNotFound:
		return "", false, nil
	default:
		return "", false, fmt.Errorf("ACR manifest lookup for %s:%s failed (HTTP %d)",
			repository, tag, response.StatusCode)
	}
}
