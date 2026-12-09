package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/3lvia/cli/pkg/auth"
	"github.com/urfave/cli/v3"
)

const markerBuildTag = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-42"

func markerDigest(character string) string { return "sha256:" + strings.Repeat(character, 64) }

func markerImage(digest string) string {
	image := deployedRegistryHost + "/core/demo-api:" + markerBuildTag
	if digest != "" {
		image += "@" + digest
	}

	return image
}

func TestResolveACRIdentity(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "acr-identity.json")
	client := "11111111-1111-1111-1111-111111111111"

	tenant := "22222222-2222-2222-2222-222222222222"
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"clientId":%q,"tenantId":%q}`, client, tenant)), 0o600); err != nil {
		t.Fatal(err)
	}

	identity, err := resolveACRIdentity("", auth.ElviaTenantID, auth.ElviaDefaultRuntimeSubscriptionID, path)
	if err != nil || identity.ClientID != client || identity.TenantID != tenant {
		t.Fatalf("metadata not resolved: %+v, %v", identity, err)
	}

	identity, err = resolveACRIdentity(
		client, auth.ElviaTenantID, auth.ElviaDefaultRuntimeSubscriptionID, "does-not-exist",
	)
	if err != nil || identity.TenantID != auth.ElviaTenantID {
		t.Fatalf("explicit client should bypass metadata: %+v, %v", identity, err)
	}

	for _, contents := range []string{"null", "[]", `"text"`, "{", `{"clientId":12}`, `{"clientId":"invalid"}`} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}

		if _, err := resolveACRIdentity("", tenant, auth.ElviaDefaultRuntimeSubscriptionID, path); err == nil {
			t.Fatalf("accepted invalid identity metadata: %s", contents)
		}
	}

	for _, fields := range [][4]string{
		{"", tenant, auth.ElviaDefaultRuntimeSubscriptionID, ""},
		{"", tenant, auth.ElviaDefaultRuntimeSubscriptionID, "does-not-exist"},
		{client, "invalid", auth.ElviaDefaultRuntimeSubscriptionID, ""},
		{client, tenant, "invalid", ""},
	} {
		if _, err := resolveACRIdentity(fields[0], fields[1], fields[2], fields[3]); err == nil {
			t.Fatalf("accepted invalid identity options: %v", fields)
		}
	}
}

func TestMarkerOptInAndDryRun(t *testing.T) {
	t.Parallel()

	for _, testCase := range []struct {
		name, provider string
		flags          []string
		wantError      bool
	}{
		{
			name: "disabled ignores metadata and provider", provider: "iss",
			flags: []string{"--acr-identity-file=missing"}, wantError: false,
		},
		{
			name: "dry run needs no credentials", provider: "gke",
			flags: []string{"--set-deployed-tags", "--dry-run"}, wantError: false,
		},
		{name: "AKS dry run", provider: "aks", flags: []string{"--set-deployed-tags", "--dry-run"}, wantError: false},
		{name: "enabled requires identity", provider: "aks", flags: []string{"--set-deployed-tags"}, wantError: true},
		{name: "ISS rejected", provider: "iss", flags: []string{"--set-deployed-tags", "--dry-run"}, wantError: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			cmd := Command()
			cmd.Action = func(ctx context.Context, c *cli.Command) error {
				markers, cleanup, err := prepareDeploymentMarkers(ctx, c, "demo-api", "core", "", "test",
					testCase.provider, "deployment", markerBuildTag, "", "", "")
				if markers != nil || cleanup != nil {
					t.Fatal("unexpected session without an actual deployment")
				}

				return err
			}

			err := cmd.Run(t.Context(), append([]string{"deploy"}, testCase.flags...))
			if (err != nil) != testCase.wantError {
				t.Fatalf("got error %v, wantError %v", err, testCase.wantError)
			}
		})
	}
}

func TestMarkerImageValidation(t *testing.T) {
	t.Parallel()

	digest := markerDigest("b")
	for _, testCase := range []struct {
		name, image, tag, digest string
		wantError                bool
	}{
		{name: "tag lookup", image: markerImage(""), tag: markerBuildTag, digest: "", wantError: false},
		{name: "pinned", image: markerImage(digest), tag: markerBuildTag, digest: digest, wantError: false},
		{name: "explicit digest", image: markerImage(""), tag: markerBuildTag, digest: digest, wantError: false},
		{
			name: "other registry", image: strings.Replace(markerImage(digest), deployedRegistryHost, "ghcr.io", 1),
			tag: markerBuildTag, digest: "", wantError: true,
		},
		{name: "wrong build", image: markerImage(digest), tag: "other", digest: "", wantError: true},
		{name: "short digest", image: markerImage("sha256:abc"), tag: markerBuildTag, digest: "", wantError: true},
		{name: "mismatch", image: markerImage(digest), tag: markerBuildTag, digest: markerDigest("c"), wantError: true},
		{name: "invalid explicit", image: markerImage(""), tag: markerBuildTag, digest: "sha256:abc", wantError: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			repository, actual, err := parseMarkerImage(testCase.image, testCase.tag, testCase.digest)
			if (err != nil) != testCase.wantError {
				t.Fatalf("error %v, wantError %v", err, testCase.wantError)
			}

			if !testCase.wantError && (repository != "core/demo-api" || (testCase.digest != "" && actual != testCase.digest)) {
				t.Fatalf("unexpected image: %s@%s", repository, actual)
			}
		})
	}
}

func TestMarkerWorkloadShapes(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{"Deployment", "StatefulSet", "Job", "CronJob"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()

			spec := fmt.Sprintf(`{"template":{"spec":{"containers":[
				{"name":"sidecar","image":"ignore"},{"name":"demo-api","image":%q}]}}}`, markerImage(""))
			if kind == "CronJob" {
				spec = `{"jobTemplate":{"spec":` + spec + `}}`
			}

			manifest := fmt.Sprintf(`{"kind":%q,"metadata":{"name":"demo-api"},"spec":%s}`, kind, spec)

			image, err := markerChartImage(manifest, strings.ToLower(kind), "demo-api")
			if err != nil || image != markerImage("") {
				t.Fatalf("image %q, error %v", image, err)
			}

			for _, invalid := range []string{
				strings.ReplaceAll(manifest, "demo-api", "other"),
				strings.Replace(manifest, `"name":"sidecar"`, `"name":"demo-api"`, 1),
				"not: [valid",
			} {
				if _, err := markerChartImage(invalid, strings.ToLower(kind), "demo-api"); err == nil {
					t.Fatalf("accepted invalid workload: %s", invalid)
				}
			}
		})
	}
}

type markerCopy struct{ digest, tag string }

type markerRegistry struct {
	t                *testing.T
	tags             map[string]string
	copies           []markerCopy
	workloadReads    int
	changeAtRead     int
	failCopy         string
	corruptCopy      bool
	unpinnedWorkload bool
	wrongRepository  bool
}

func (registry *markerRegistry) run(
	_ context.Context, env []string, input, name string, args ...string,
) (string, error) {
	registry.t.Helper()

	if input != "" {
		registry.t.Fatal("rotation must not pass credentials")
	}

	if name == "kubectl" {
		if env != nil {
			registry.t.Fatal("kubectl must inherit caller identity")
		}

		registry.workloadReads++

		generation := 1
		if registry.changeAtRead != 0 && registry.workloadReads >= registry.changeAtRead {
			generation++
		}

		image := markerImage(markerDigest("d"))
		if registry.unpinnedWorkload {
			image = markerImage("")
		}

		if registry.wrongRepository {
			image = strings.Replace(image, "core/demo-api", "another/repo", 1)
		}

		return fmt.Sprintf(`{"kind":"Deployment","metadata":{"name":"demo-api","uid":"uid-1","generation":%d},
			"spec":{"template":{"spec":{"containers":[{"name":"demo-api","image":%q}]}}}}`, generation, image), nil
	}

	if !slices.Contains(env, "AZURE_CONFIG_DIR=isolated") || !slices.Contains(env, "DOCKER_CONFIG=isolated") {
		registry.t.Fatal("registry commands must use isolated credentials")
	}

	if name == "docker" {
		tag := strings.Split(args[5], ":")[1]
		if tag == registry.failCopy {
			return "", errors.New("copy failed")
		}

		digest := strings.Split(args[6], "@")[1]
		if !reflect.DeepEqual(args[:4], []string{"buildx", "imagetools", "create", "--prefer-index=false"}) {
			registry.t.Fatalf("unexpected copy command %v", args)
		}

		registry.copies = append(registry.copies, markerCopy{digest: digest, tag: tag})

		registry.tags[tag] = digest
		if registry.corruptCopy {
			registry.tags[tag] = markerDigest("f")
		}

		return "", nil
	}

	if name != "az" || !slices.Contains(args, auth.ElviaDefaultRuntimeSubscriptionID) {
		registry.t.Fatalf("unexpected command %s %v", name, args)
	}

	if slices.Contains(args, "show-tags") {
		tags := make([]string, 0, len(registry.tags))
		for tag := range registry.tags {
			tags = append(tags, tag)
		}

		data, err := json.Marshal(tags)
		if err != nil {
			registry.t.Fatal(err)
		}

		return string(data), nil
	}

	image := args[slices.Index(args, "--image")+1]
	tag := strings.Split(image, ":")[1]

	digest, exists := registry.tags[tag]
	if !exists {
		return "", errors.New("unexpected missing source tag")
	}

	return digest, nil
}

func TestDeploymentMarkerRotation(t *testing.T) {
	t.Parallel()

	marker := "deployed-test-gke"
	for _, testCase := range []struct {
		name         string
		tags         map[string]string
		want         []markerCopy
		changeAtRead int
		failCopy     string
		corruptCopy  bool
		wantError    bool
	}{
		{
			name: "first", tags: map[string]string{}, want: []markerCopy{{markerDigest("d"), marker}},
			changeAtRead: 0, failCopy: "", corruptCopy: false, wantError: false,
		},
		{
			name: "one previous", tags: map[string]string{marker: markerDigest("a")},
			want:         []markerCopy{{markerDigest("a"), marker + "-previous-1"}, {markerDigest("d"), marker}},
			changeAtRead: 0, failCopy: "", corruptCopy: false, wantError: false,
		},
		{
			name: "full", tags: map[string]string{
				marker: markerDigest("c"), marker + "-previous-1": markerDigest("b"),
				marker + "-previous-2": markerDigest("a"), marker + "-previous-3": markerDigest("0"),
				"deployed-test-aks": markerDigest("e"),
			},
			want: []markerCopy{
				{markerDigest("a"), marker + "-previous-3"},
				{markerDigest("b"), marker + "-previous-2"},
				{markerDigest("c"), marker + "-previous-1"},
				{markerDigest("d"), marker},
			},
			changeAtRead: 0, failCopy: "", corruptCopy: false, wantError: false,
		},
		{
			name: "same digest", tags: map[string]string{marker: markerDigest("d")}, want: nil,
			changeAtRead: 0, failCopy: "", corruptCopy: false, wantError: false,
		},
		{
			name: "missing history", tags: map[string]string{marker + "-previous-2": markerDigest("a")},
			want:         []markerCopy{{markerDigest("a"), marker + "-previous-3"}, {markerDigest("d"), marker}},
			changeAtRead: 0, failCopy: "", corruptCopy: false, wantError: false,
		},
		{
			name: "changed before rotation", tags: map[string]string{marker: markerDigest("a")},
			want: nil, changeAtRead: 2, failCopy: "", corruptCopy: false, wantError: true,
		},
		{
			name: "changed before current", tags: map[string]string{marker: markerDigest("a")}, changeAtRead: 3,
			want: []markerCopy{{markerDigest("a"), marker + "-previous-1"}}, failCopy: "", corruptCopy: false, wantError: true,
		},
		{
			name: "copy failure", tags: map[string]string{marker: markerDigest("a")},
			failCopy: marker + "-previous-1", want: nil, changeAtRead: 0, corruptCopy: false, wantError: true,
		},
		{
			name: "digest not preserved", tags: map[string]string{}, corruptCopy: true,
			want: []markerCopy{{markerDigest("d"), marker}}, changeAtRead: 0, failCopy: "", wantError: true,
		},
		{
			name: "invalid source digest", tags: map[string]string{marker: "sha256:bad"},
			want: nil, changeAtRead: 0, failCopy: "", corruptCopy: false, wantError: true,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			registry := &markerRegistry{
				t: t, tags: testCase.tags, changeAtRead: testCase.changeAtRead,
				failCopy: testCase.failCopy, corruptCopy: testCase.corruptCopy, copies: nil, workloadReads: 0,
				unpinnedWorkload: false, wrongRepository: false,
			}
			markers := testMarkers(registry, marker)

			err := markers.update(t.Context())
			if (err != nil) != testCase.wantError {
				t.Fatalf("error %v, wantError %v", err, testCase.wantError)
			}

			if !reflect.DeepEqual(registry.copies, testCase.want) {
				t.Fatalf("copies %v, want %v", registry.copies, testCase.want)
			}

			if digest, exists := registry.tags["deployed-test-aks"]; exists && digest != markerDigest("e") {
				t.Fatal("changed another provider's marker")
			}
		})
	}
}

func testMarkers(registry *markerRegistry, marker string) *deploymentMarkers {
	return &deploymentMarkers{
		session: &acrTagSession{
			run: registry.run, subscription: auth.ElviaDefaultRuntimeSubscriptionID,
			env: []string{"AZURE_CONFIG_DIR=isolated", "DOCKER_CONFIG=isolated"},
		},
		application: "demo-api", namespace: "core", workload: "deployment",
		repository: "core/demo-api", digest: markerDigest("d"), imageTag: markerBuildTag, marker: marker,
		helmImageTag: markerBuildTag,
	}
}

func TestMarkerRejectsUnexpectedWorkloadBeforeWrites(t *testing.T) {
	t.Parallel()

	for _, unpinned := range []bool{false, true} {
		registry := &markerRegistry{
			t: t, tags: map[string]string{}, unpinnedWorkload: unpinned, wrongRepository: !unpinned,
			copies: nil, workloadReads: 0, changeAtRead: 0, failCopy: "", corruptCopy: false,
		}

		markers := testMarkers(registry, "deployed-test-aks")
		if err := markers.update(t.Context()); err == nil {
			t.Fatal("accepted unexpected workload image")
		}

		if len(registry.copies) != 0 {
			t.Fatal("wrote tags for unexpected workload")
		}
	}
}

func TestAzureTagOIDCResponse(t *testing.T) {
	t.Parallel()

	for _, response := range []struct {
		name, body string
		status     int
		wantError  bool
	}{
		{name: "valid", body: `{"value":"oidc-secret"}`, status: http.StatusOK, wantError: false},
		{name: "missing", body: `{}`, status: http.StatusOK, wantError: true},
		{name: "malformed", body: `{`, status: http.StatusOK, wantError: true},
		{name: "wrong type", body: `{"value":12}`, status: http.StatusOK, wantError: true},
		{name: "multiline", body: `{"value":"secret\ninjected"}`, status: http.StatusOK, wantError: true},
		{name: "unauthorized", body: "oidc-secret", status: http.StatusUnauthorized, wantError: true},
	} {
		t.Run(response.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.Header.Get("Authorization") != "Bearer request-secret" {
					t.Error("OIDC authorization missing")
				}

				writer.WriteHeader(response.status)

				if _, err := io.WriteString(writer, response.body); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()

			token, err := requestAzureTagToken(t.Context(), server.Client(), server.URL, "request-secret")
			if (err != nil) != response.wantError {
				t.Fatalf("error %v, wantError %v", err, response.wantError)
			}

			if !response.wantError && token != "oidc-secret" {
				t.Fatalf("unexpected token %q", token)
			}

			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Fatal("OIDC error disclosed credentials")
			}
		})
	}
}

func TestACRConfigurationCleanupAfterLoginFailure(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("TMP", directory)
	t.Setenv("TEMP", directory)
	t.Setenv("TMPDIR", directory)
	t.Setenv("AZURE_CONFIG_DIR", "caller-azure")
	t.Setenv("DOCKER_CONFIG", "caller-docker")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", "")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "")

	identity := acrIdentity{
		ClientID: "11111111-1111-1111-1111-111111111111",
		TenantID: auth.ElviaTenantID, SubscriptionID: auth.ElviaDefaultRuntimeSubscriptionID,
	}

	session, cleanup, err := newACRTagSession(t.Context(), identity, runTagCommand)
	if err == nil || session != nil || cleanup != nil {
		t.Fatalf("expected login failure: session %v, cleanup nil %v, error %v", session, cleanup == nil, err)
	}

	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 0 {
		t.Fatal("temporary ACR credentials not cleaned up after login failure")
	}

	if os.Getenv("AZURE_CONFIG_DIR") != "caller-azure" || os.Getenv("DOCKER_CONFIG") != "caller-docker" {
		t.Fatal("caller credentials changed")
	}
}

func TestACRLoginIsolationAndCleanup(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Query().Get("audience") != "api://AzureADTokenExchange" ||
			request.URL.Query().Get("existing") != "value" {
			t.Error("OIDC audience or existing query missing")
		}

		if _, err := io.WriteString(writer, `{"value":"oidc-secret"}`); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	transport := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport

	t.Cleanup(func() { http.DefaultTransport = transport })
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", server.URL+"?existing=value")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "request-secret")
	t.Setenv("AZURE_CONFIG_DIR", "caller-azure")
	t.Setenv("DOCKER_CONFIG", "caller-docker")

	identity := acrIdentity{
		ClientID: "11111111-1111-1111-1111-111111111111",
		TenantID: auth.ElviaTenantID, SubscriptionID: auth.ElviaDefaultRuntimeSubscriptionID,
	}

	var (
		isolatedDirectory string
		calls             []string
	)

	run := func(_ context.Context, env []string, input, name string, args ...string) (string, error) {
		calls = append(calls, name+" "+args[0])

		for _, variable := range env {
			if strings.HasPrefix(variable, "AZURE_CONFIG_DIR=") && variable != "AZURE_CONFIG_DIR=caller-azure" {
				isolatedDirectory = filepath.Dir(strings.TrimPrefix(variable, "AZURE_CONFIG_DIR="))
			}
		}

		if isolatedDirectory == "" ||
			!slices.Contains(env, "DOCKER_CONFIG="+filepath.Join(isolatedDirectory, "docker")) {
			t.Fatal("login did not use isolated Azure/Docker configuration")
		}

		if name == "docker" {
			if input != "acr-secret" || !slices.Contains(args, "--password-stdin") || slices.Contains(args, input) {
				t.Fatal("Docker credentials must be supplied via stdin")
			}

			return "", nil
		}

		if input != "" {
			t.Fatal("unexpected stdin for Azure command")
		}

		if args[0] == "login" {
			if !slices.Contains(args, identity.ClientID) || !slices.Contains(args, "oidc-secret") {
				t.Fatal("Azure login did not use explicit ACR identity and OIDC")
			}

			return "", nil
		}

		return "acr-secret", nil
	}

	session, cleanup, err := newACRTagSession(t.Context(), identity, run)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := cleanup(); err != nil {
			t.Error(err)
		}
	}()

	if session.subscription != identity.SubscriptionID ||
		!reflect.DeepEqual(calls, []string{"az login", "az acr", "docker login"}) {
		t.Fatalf("unexpected authentication sequence: %v", calls)
	}

	if os.Getenv("AZURE_CONFIG_DIR") != "caller-azure" || os.Getenv("DOCKER_CONFIG") != "caller-docker" {
		t.Fatal("caller credentials changed")
	}

	if err := cleanup(); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(isolatedDirectory); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("isolated credentials not removed")
	}
}

func TestTagCommandDoesNotExposeCredentials(t *testing.T) {
	t.Parallel()

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	output, err := runTagCommand(t.Context(), append(os.Environ(), "3LV_TAG_TEST_PROCESS=true"),
		"stdin-secret", executable, "-test.run=^TestTagCommandProcess$", "argument-secret")
	if err == nil || output != "" {
		t.Fatalf("expected failure without output, got %q, %v", output, err)
	}

	if strings.Contains(err.Error(), "secret") {
		t.Fatal("subprocess failure disclosed credentials")
	}
}

func TestTagCommandProcess(t *testing.T) {
	t.Parallel()

	if os.Getenv("3LV_TAG_TEST_PROCESS") != "true" {
		return
	}

	input, err := io.ReadAll(os.Stdin)
	if err != nil || string(input) != "stdin-secret" {
		t.Fatal("token not supplied via stdin")
	}

	if _, err := fmt.Fprintln(os.Stdout, "stdout-secret"); err != nil {
		t.Fatal(err)
	}

	if _, err := fmt.Fprintln(os.Stderr, "stderr-secret"); err != nil {
		t.Fatal(err)
	}

	t.Fatal("argument-secret")
}

func TestPinnedMarkerImageTag(t *testing.T) {
	t.Parallel()

	digest := markerDigest("d")
	for _, testCase := range []struct {
		name, mode, want string
		wantError        bool
	}{
		{name: "digest supported", mode: "digest", want: markerBuildTag, wantError: false},
		{name: "old chart", mode: "tag", want: markerBuildTag + "@" + digest, wantError: false},
		{name: "ignores overrides", mode: "ignore", want: "", wantError: true},
		{name: "wrong image", mode: "wrong", want: "", wantError: true},
		{name: "render error", mode: "error", want: "", wantError: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			render := func(tag, pin string) (string, error) {
				switch testCase.mode {
				case "digest":
					return deployedRegistryHost + "/core/demo-api:" + tag + "@" + pin, nil
				case "tag":
					return deployedRegistryHost + "/core/demo-api:" + tag, nil
				case "ignore":
					return markerImage(""), nil
				case "wrong":
					return "ghcr.io/other/image:tag", nil
				default:
					return "", errors.New("render failed")
				}
			}

			tag, err := pinnedMarkerImageTag(markerBuildTag, "core/demo-api", digest, render)
			if (err != nil) != testCase.wantError || tag != testCase.want {
				t.Fatalf("got %q, %v; want %q, wantError %v", tag, err, testCase.want, testCase.wantError)
			}
		})
	}
}
