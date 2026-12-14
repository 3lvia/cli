## 📖 Examples

`3lv` assumes that you are in the git repository of the project you are working on.

## Init

### Create a new configuration file

```bash
# you will be prompted for input
3lv init
```

This will create a `3lv.yml` file in the root of your repository.
The advantage of having a configuration file is that you can avoid typing the same options every time you run a command.
See [here](configuration.md) for more information.

## Build

### Build a container for a .NET project

```bash
3lv build --project-file src/MyProject.csproj --system-name core my-cool-application
# or use shorthand
3lv build -f src/MyProject.csproj -s core my-cool-application
# or with 3lv.yml
3lv build my-cool-application
```

### Build a container for a .NET project and push it to Elvia's registry

```bash
3lv build --project-file src/MyProject.csproj --system-name core --push my-cool-application
# or use shorthand
3lv build -f src/MyProject.csproj -s core -p my-cool-application
# or with 3lv.yml
3lv build -p my-cool-application
```

### Build a container for a Go project and push it to GitHub Container Registry

```bash
3lv build --project-file src/MyProject.csproj --system-name core --push --registry ghcr my-cool-application
# or use shorthand
3lv build -f src/MyProject.csproj -s core -p -r ghcr my-cool-application
# or with 3lv.yml
3lv build -p -r ghcr my-cool-application
```

### Generate a Dockerfile for a .NET project

```bash
3lv build --project-file src/MyProject.csproj --system-name core --generate-only my-cool-application
# or use shorthand
3lv build -f src/MyProject.csproj -s core -G my-cool-application
# or with 3lv.yml
3lv build -G my-cool-application
```

## Deploy

### Keep deployment-history markers in ACR (opt-in)

In GitHub Actions, add these options to the usual `3lv deploy` arguments:

```bash
3lv deploy --set-deployed-tags --acr-identity-file "$RUNNER_TEMP/image-digest-download/acr-identity.json" \
  --system-name core --environment test --runtime-cloud-provider aks \
  --helm-values-file CI/values.yaml --image-tag "$IMAGE_TAG" demo-api
```

`--set-deployed-tags` defaults to `false` (`3LV_SET_DEPLOYED_TAGS`). With it disabled,
no additional ACR identity, metadata or registry writes are required.
It supports AKS/GKE and `containerregistryelvia.azurecr.io` only. The image tag can be the build tag
`<full-commit-SHA>-<run-number>` or any additional tag (e.g. `<sha>-<run>-dev` or a release tag); the markers
are set on the digest of that tag, in addition to the tag itself. The rendered main container determines the image repository.
Before Helm deployment, the CLI requires a valid digest: either `--image-digest`,
the digest already in the rendered image, or a successful lookup using the separate ACR identity.
This strict lookup applies even with `--resolve-image-digest=false`.
The CLI checks the pinned chart output before deployment. For older charts that
ignore `image.digest`, it supplies `image.tag=<build-tag>@<digest>` instead;
the workload image must still render as `<repository>:<build-tag>@<digest>`.

The Build action's `acr-identity.json` supplies `clientId` and optional `tenantId`.
Alternatively, pass `--acr-client-id`; an explicit client ID overrides metadata.
`--acr-tenant-id` defaults to Elvia's tenant and `--acr-subscription-id` to the
production runtime subscription containing ACR. All four ACR options also accept
`3LV_ACR_CLIENT_ID`, `3LV_ACR_TENANT_ID`, `3LV_ACR_SUBSCRIPTION_ID` and
`3LV_ACR_IDENTITY_FILE`. Do not use the AKS client ID as the ACR identity.

The job needs `id-token: write` and the ACR identity must trust its deployment
environment in GitHub OIDC, including for GKE. The Azure session is
isolated in a temporary directory; the caller's Kubernetes/Azure session is unchanged.
Markers are read and written directly against the registry API, so tagging needs no Docker.
`--dry-run` performs no marker writes or additional ACR login and does not
require ACR identity metadata.

When tagging is enabled, the CLI logs elapsed seconds and success/failure for each
Azure CLI command, registry request, Helm render and GitHub OIDC token request. Timing messages
contain only fixed operation names, never command arguments, credentials or output.

After successful rollout, before events and Grafana annotations, the CLI rotates
`deployed-test-aks-previous-2` to `-previous-3`, `-previous-1` to `-previous-2`, and
`deployed-test-aks` to `-previous-1`, then sets `deployed-test-aks` to the
deployed digest. Names follow the environment/provider. Missing history is skipped;
deploying the same current digest does not rotate. Jobs/CronJobs are marked after
Helm succeeds, without waiting for job completion.

Workloads remain pinned to their build tag and digest. No images, build tags or
legacy markers are deleted. Existing `-previous-4` and older markers are left unchanged,
but are no longer maintained. Marker failures fail the CLI even though deployment
may already have succeeded. Rotation is not atomic; serialize deployments per
image repository/environment/provider. Tagging uses the validated chart image and
digest; it does not query Kubernetes to detect concurrent workload changes.

This CLI option does not itself change the shared Deploy action or enable it in
caller workflows; those integrations require a compatible CLI release.

## Scan

## Scan a container for vulnerabilities

```bash
3lv scan my-cool-image
```

### Scan a container for critical vulnerabilities only

```bash
3lv scan --severity CRITICAL my-cool-image
# or use shorthand
3lv scan -S CRITICAL my-cool-image
```

### Scan a container for vulnerabilities and output the results to JSON and Markdown

```bash
3lv scan --formats json,markdown my-cool-image
# or use shorthand
3lv scan -F json,markdown my-cool-image
```

## GitHub Actions

### Generate a GitHub Actions workflow for deploying to Kubernetes

This assumes you are currently in the root of your repository (hence the `.` at the end of the command).

```bash
3lv github-actions --system-name core --application-name my-cool-application --project-file src/MyProject.csproj .
# or use shorthand
3lv gha -s core -a my-cool-application -f src/MyProject.csproj .
```

Remember to also add your repository to your system in the registry [3lvia/systems](https://github.com/3lvia/systems)
(`systems/<system>.yaml`) to enable access from GitHub Actions to Kubernetes.

### Generate a GitHub Actions workflow for deploying to ISS, using an existing Helm values fils

```bash
3lv github-actions --system-name core --application-name my-cool-application --runtime-cloud-provider iss --helm-values-file CI/values.yaml --project-file src/MyProject.csproj
# or use shorthand
3lv gha -s core -a my-cool-application -r iss -F CI/values.yaml -f src/MyProject.csproj
```

Remember to also add your repository to the list of repositories in the `github-actions-deploy`-module
in [iss-terraform](https://github.com/3lvia/iss-terraform) to enable access from GitHub Actions to ISS.

## Create - :warning: DEPRECATED :warning:

### Create a new .NET 8 API in the current directory

```bash
3lv create --system-name core --application-name my-cool-application --template dotnet8-webapi .
# or use shorthand
3lv create -s core -a my-cool-application -t dotnet8-webapi .
```

### Create a new Python API in the current directory

```bash
3lv create --system-name core --application-name my-cool-application --template python-webapi .
# or use shorthand
3lv create -s core -a my-cool-application -t python-webapi .
```

### Create a new Go API in the current directory

```bash
3lv create --system-name core --application-name my-cool-application --template go-webapi .
# or use shorthand
3lv create -s core -a my-cool-application -t go-webapi .
```

### Create a new .NET 8 API in the `applications` directory of a monorepo, putting the GitHub Actions workflows in the the root of the repository

```bash
3lv create --system-name core --application-name my-cool-application --template dotnet8-webapi --github-actions-directory . applications
# or use shorthand
3lv create -s core -a my-cool-application -t dotnet8-webapi -G . applications
```
