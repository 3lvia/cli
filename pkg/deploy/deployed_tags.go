package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/3lvia/cli/pkg/auth"
	"github.com/3lvia/cli/pkg/command"
	"github.com/3lvia/cli/pkg/style"
	"github.com/urfave/cli/v3"
	"gopkg.in/yaml.v3"
)

const (
	deployedRegistry     = "containerregistryelvia"
	deployedRegistryHost = deployedRegistry + ".azurecr.io"
)

var (
	deployedDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	deployedImagePattern  = regexp.MustCompile(`^` + regexp.QuoteMeta(deployedRegistryHost) +
		`/([a-z0-9][a-z0-9._/-]*):([0-9a-f]{40}-[0-9]+)(?:@(sha256:[0-9a-f]{64}))?$`)
	deployedUUIDPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

func deployedTagFlags() []cli.Flag {
	return []cli.Flag{
		&cli.BoolFlag{
			Name: "set-deployed-tags",
			Usage: "Keep deployed-<environment>-<provider> and two previous ACR digest markers after rollout. " +
				"Requires separate ACR OIDC trust; failures fail the command.",
			Sources: cli.EnvVars("3LV_SET_DEPLOYED_TAGS"),
		},
		&cli.StringFlag{
			Name:    "acr-client-id",
			Usage:   "ACR client ID, separate from the AKS identity. Overrides Build identity metadata.",
			Sources: cli.EnvVars("3LV_ACR_CLIENT_ID"),
		},
		&cli.StringFlag{
			Name:    "acr-tenant-id",
			Usage:   "ACR tenant ID. Build identity metadata may supply it when no client ID override is set.",
			Value:   auth.ElviaTenantID,
			Sources: cli.EnvVars("3LV_ACR_TENANT_ID"),
		},
		&cli.StringFlag{
			Name:    "acr-subscription-id",
			Usage:   "Subscription ID of Elvia's ACR.",
			Value:   auth.ElviaDefaultRuntimeSubscriptionID,
			Sources: cli.EnvVars("3LV_ACR_SUBSCRIPTION_ID"),
		},
		&cli.StringFlag{
			Name:    "acr-identity-file",
			Usage:   "Path to acr-identity.json from the Build action, containing clientId and optional tenantId.",
			Sources: cli.EnvVars("3LV_ACR_IDENTITY_FILE"),
		},
	}
}

type acrIdentity struct {
	ClientID       string `json:"clientId"`
	TenantID       string `json:"tenantId"`
	SubscriptionID string `json:"-"`
}

func resolveACRIdentity(client, tenant, subscription, path string) (acrIdentity, error) {
	identity := acrIdentity{ClientID: client, TenantID: tenant, SubscriptionID: subscription}
	if client == "" {
		if path == "" {
			return identity, errors.New("--acr-client-id or --acr-identity-file from the updated Build action is required")
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return identity, fmt.Errorf("could not read Build ACR identity metadata: %w", err)
		}

		var metadata *acrIdentity
		if err := json.Unmarshal(data, &metadata); err != nil || metadata == nil {
			return identity, errors.New("Build ACR identity metadata must be a JSON object with string clientId and tenantId")
		}

		identity.ClientID = metadata.ClientID
		if metadata.TenantID != "" {
			identity.TenantID = metadata.TenantID
		}
	}

	for _, field := range []struct{ name, value string }{
		{"ACR client ID", identity.ClientID},
		{"ACR tenant ID", identity.TenantID},
		{"ACR subscription ID", identity.SubscriptionID},
	} {
		if !deployedUUIDPattern.MatchString(field.value) {
			return identity, fmt.Errorf("%s must be a valid UUID", field.name)
		}
	}

	return identity, nil
}

// Unlike command.Run, this path never logs arguments or subprocess output: both may contain credentials.
func runTagCommand(ctx context.Context, env []string, input, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env

	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}

	started := time.Now()
	output, err := cmd.Output()
	logTagTiming(tagCommandOperation(name, args), started, err)

	if err != nil {
		return "", fmt.Errorf("%s command failed; output withheld to protect credentials: %w", name, err)
	}

	return strings.TrimSpace(string(output)), nil
}

func tagCommandOperation(name string, args []string) string {
	for _, operation := range []string{
		"az login",
		"az acr login",
		"docker login",
		"docker buildx imagetools create",
	} {
		parts := strings.Fields(operation)
		if name == parts[0] && len(args) >= len(parts)-1 && slices.Equal(args[:len(parts)-1], parts[1:]) {
			return operation
		}
	}

	return "external command"
}

func logTagTiming(operation string, started time.Time, err error) {
	status := "succeeded"
	if err != nil {
		status = "failed"
	}

	style.PrintInfo(fmt.Sprintf("Deployment tagging: %s %s in %.3fs.\n",
		operation, status, time.Since(started).Seconds()))
}

type tagCommandRunner func(context.Context, []string, string, string, ...string) (string, error)

type acrTagSession struct {
	env          []string
	subscription string
	run          tagCommandRunner
	registry     manifestDigestReader
}

func (session *acrTagSession) acr(ctx context.Context, args ...string) (string, error) {
	args = append([]string{"acr"}, args...)
	args = append(args, "--subscription", session.subscription, "--only-show-errors")

	return session.run(ctx, session.env, "", "az", args...)
}

func (session *acrTagSession) digest(ctx context.Context, repository, tag string) (string, bool, error) {
	digest, found, err := session.registry.manifestDigest(ctx, repository, tag)
	if err != nil {
		return "", false, fmt.Errorf("could not resolve ACR digest for %s:%s: %w", repository, tag, err)
	}

	if found && !deployedDigestPattern.MatchString(digest) {
		return "", false, fmt.Errorf("ACR returned an invalid digest for %s:%s", repository, tag)
	}

	return digest, found, nil
}

func azureTagToken(ctx context.Context) (string, error) {
	endpoint, err := url.Parse(os.Getenv("ACTIONS_ID_TOKEN_REQUEST_URL"))
	requestToken := os.Getenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN")

	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || requestToken == "" {
		return "", errors.New("GitHub OIDC request URL and token are required; grant id-token: write")
	}

	query := endpoint.Query()
	query.Set("audience", "api://AzureADTokenExchange")
	endpoint.RawQuery = query.Encode()

	client := &http.Client{
		Timeout:   30 * time.Second,
		Transport: nil,
		Jar:       nil,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	started := time.Now()
	token, err := requestAzureTagToken(ctx, client, endpoint.String(), requestToken)
	logTagTiming("GitHub OIDC token request", started, err)

	return token, err
}

func requestAzureTagToken(ctx context.Context, client *http.Client, endpoint, requestToken string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", errors.New("could not create GitHub OIDC request")
	}

	request.Header.Set("Authorization", "Bearer "+requestToken)

	response, err := client.Do(request)
	if err != nil {
		return "", errors.New("could not obtain Azure OIDC token for ACR tagging")
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub OIDC request failed (HTTP %d)", response.StatusCode)
	}

	var token struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1024*1024)).Decode(&token); err != nil ||
		token.Value == "" || strings.ContainsAny(token.Value, "\r\n") {
		return "", errors.New("GitHub returned an invalid OIDC token")
	}

	return token.Value, nil
}

func newACRTagSession(
	ctx context.Context, identity acrIdentity, run tagCommandRunner,
) (*acrTagSession, func() error, error) {
	directory, err := os.MkdirTemp("", "3lv-deployed-tags-")
	if err != nil {
		return nil, nil, fmt.Errorf("could not create isolated ACR configuration: %w", err)
	}

	cleanup := func() error { return os.RemoveAll(directory) }
	session := &acrTagSession{
		env: append(os.Environ(),
			"AZURE_CONFIG_DIR="+filepath.Join(directory, "azure"),
			"DOCKER_CONFIG="+filepath.Join(directory, "docker")),
		subscription: identity.SubscriptionID,
		run:          run,
		registry:     nil,
	}

	accessToken, err := session.login(ctx, identity)
	if err != nil {
		return nil, nil, errors.Join(err, cleanup())
	}

	session.registry = newACRRegistryClient(accessToken)

	return session, cleanup, nil
}

func (session *acrTagSession) login(ctx context.Context, identity acrIdentity) (string, error) {
	token, err := azureTagToken(ctx)
	if err != nil {
		return "", err
	}

	_, err = session.run(ctx, session.env, "", "az", "login", "--service-principal",
		"--username", identity.ClientID, "--tenant", identity.TenantID,
		"--federated-token", token, "--output", "none")
	if err != nil {
		return "", fmt.Errorf("ACR service principal login failed: %w", err)
	}

	accessToken, err := session.acr(ctx, "login", "--name", deployedRegistry,
		"--expose-token", "--query", "accessToken", "--output", "tsv")
	if err != nil {
		return "", err
	}

	if accessToken == "" || strings.ContainsAny(accessToken, "\r\n") {
		return "", errors.New("ACR returned an invalid login token")
	}

	_, err = session.run(ctx, session.env, accessToken, "docker", "login", deployedRegistryHost,
		"--username", "00000000-0000-0000-0000-000000000000", "--password-stdin")
	if err != nil {
		return "", err
	}

	return accessToken, nil
}

type deploymentMarkers struct {
	session                    *acrTagSession
	repository, digest, marker string
	helmImageTag               string
}

func parseMarkerImage(image, imageTag, expectedDigest string) (string, string, error) {
	match := deployedImagePattern.FindStringSubmatch(image)
	if match == nil {
		return "", "", errors.New("deployment tagging requires an Elvia ACR image " +
			"repository:<full-commit-SHA>-<run-number> with an optional @sha256:<digest>")
	}

	if match[2] != imageTag {
		return "", "", errors.New("the main container image tag does not match --image-tag")
	}

	digest := match[3]

	if expectedDigest != "" {
		if !deployedDigestPattern.MatchString(expectedDigest) {
			return "", "", errors.New("--image-digest must be sha256 followed by 64 lowercase hexadecimal characters")
		}

		if digest != "" && digest != expectedDigest {
			return "", "", errors.New("the main container digest does not match --image-digest")
		}

		digest = expectedDigest
	}

	return match[1], digest, nil
}

func markerChartImage(manifests, workloadType, application string) (string, error) {
	decoder := yaml.NewDecoder(bytes.NewBufferString(manifests))

	for {
		var workload renderedWorkload
		if err := decoder.Decode(&workload); err != nil {
			if errors.Is(err, io.EOF) {
				return "", errors.New("main workload not found in rendered chart")
			}

			return "", errors.New("could not parse rendered chart for deployment tagging")
		}

		if strings.EqualFold(workload.Kind, workloadType) && workload.Metadata.Name == application {
			return workload.mainImage()
		}
	}
}

func prepareDeploymentMarkers(
	ctx context.Context, c *cli.Command,
	application, namespace, values, environment, provider, workload, imageTag, imageDigest, repository, commit string,
) (*deploymentMarkers, func() error, error) {
	if !c.Bool("set-deployed-tags") {
		return nil, nil, nil
	}

	if provider != "aks" && provider != "gke" {
		return nil, nil, errors.New("--set-deployed-tags supports only AKS/GKE with Elvia ACR")
	}

	// A dry-run must not require deployment credentials or log in to ACR/Docker.
	if c.Bool("dry-run") {
		return nil, nil, nil
	}

	identity, err := resolveACRIdentity(c.String("acr-client-id"), c.String("acr-tenant-id"),
		c.String("acr-subscription-id"), c.String("acr-identity-file"))
	if err != nil {
		return nil, nil, err
	}

	render := func(tag, digest string) (string, error) {
		started := time.Now()
		rendered := helmTemplateCommand(application, namespace, values, environment, workload,
			tag, digest, repository, commit, false, &command.RunOptions{Quiet: true})
		logTagTiming("helm template", started, rendered.Error)

		if command.IsError(rendered) {
			return "", fmt.Errorf("could not render chart for deployment tagging: %w", rendered.Error)
		}

		return markerChartImage(rendered.Output, workload, application)
	}

	image, err := render(imageTag, "")
	if err != nil {
		return nil, nil, err
	}

	imageRepository, digest, err := parseMarkerImage(image, imageTag, imageDigest)
	if err != nil {
		return nil, nil, err
	}

	session, cleanup, err := newACRTagSession(ctx, identity, runTagCommand)
	if err != nil {
		return nil, nil, err
	}

	if digest == "" {
		var found bool

		digest, found, err = session.digest(ctx, imageRepository, imageTag)
		if err == nil && !found {
			err = fmt.Errorf("ACR has no image %s:%s", imageRepository, imageTag)
		}

		if err != nil {
			return nil, nil, errors.Join(err, cleanup())
		}
	}

	helmImageTag, err := pinnedMarkerImageTag(imageTag, imageRepository, digest, render)
	if err != nil {
		return nil, nil, errors.Join(err, cleanup())
	}

	return &deploymentMarkers{
		session: session, repository: imageRepository, digest: digest,
		marker:       "deployed-" + environment + "-" + provider,
		helmImageTag: helmImageTag,
	}, cleanup, nil
}

func pinnedMarkerImageTag(
	imageTag, repository, digest string,
	render func(tag, digest string) (string, error),
) (string, error) {
	base := deployedRegistryHost + "/" + repository + ":" + imageTag
	expected := base + "@" + digest

	image, err := render(imageTag, digest)
	if err != nil {
		return "", err
	}

	if image == expected {
		return imageTag, nil
	}

	// Older charts ignore image.digest, but preserve a digest supplied as part of image.tag.
	if image == base {
		pinnedTag := imageTag + "@" + digest

		image, err = render(pinnedTag, digest)
		if err != nil {
			return "", err
		}

		if image == expected {
			return pinnedTag, nil
		}
	}

	return "", errors.New("Helm chart does not render the expected build tag and digest; refusing deployment tagging")
}

func (markers *deploymentMarkers) copyTag(ctx context.Context, digest, tag string) error {
	_, err := markers.session.run(ctx, markers.session.env, "", "docker", "buildx", "imagetools", "create",
		"--prefer-index=false", "--tag", deployedRegistryHost+"/"+markers.repository+":"+tag,
		deployedRegistryHost+"/"+markers.repository+"@"+digest)
	if err != nil {
		return fmt.Errorf("could not copy deployment marker %s: %w", tag, err)
	}

	actual, found, err := markers.session.digest(ctx, markers.repository, tag)
	if err != nil {
		return err
	}

	if !found || actual != digest {
		return fmt.Errorf("marker %s did not preserve the deployed digest", tag)
	}

	return nil
}

// lookupSources resolves the existing marker tags concurrently; missing tags are left out of the result.
func (markers *deploymentMarkers) lookupSources(ctx context.Context, tags []string) (map[string]string, error) {
	type lookup struct {
		digest string
		found  bool
		err    error
	}

	results := make([]lookup, len(tags))

	var group sync.WaitGroup

	for index, tag := range tags {
		group.Go(func() {
			digest, found, err := markers.session.digest(ctx, markers.repository, tag)
			results[index] = lookup{digest: digest, found: found, err: err}
		})
	}

	group.Wait()

	digests := make(map[string]string)

	for index, result := range results {
		if result.err != nil {
			return nil, result.err
		}

		if result.found {
			digests[tags[index]] = result.digest
		}
	}

	return digests, nil
}

func (markers *deploymentMarkers) update(ctx context.Context) error {
	sources := []string{markers.marker, markers.marker + "-previous-1"}

	previous, err := markers.lookupSources(ctx, sources)
	if err != nil {
		return err
	}

	if previous[markers.marker] == markers.digest {
		style.PrintInfo("Deployment marker already points to the deployed digest; not rotating.\n")

		return nil
	}

	for index, source := range slices.Backward(sources) {
		if digest, exists := previous[source]; exists {
			if err := markers.copyTag(ctx, digest, fmt.Sprintf("%s-previous-%d", markers.marker, index+1)); err != nil {
				return err
			}
		}
	}

	if err := markers.copyTag(ctx, markers.digest, markers.marker); err != nil {
		return err
	}

	style.PrintInfo(fmt.Sprintf(
		"Tagged %s:%s (two previous deployments retained).\n", markers.repository, markers.marker,
	))

	return nil
}
