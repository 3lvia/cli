package deploy

import (
	"strings"
	"testing"

	"github.com/3lvia/cli/pkg/command"
)

func TestCheckHelmInstalledCommand(t *testing.T) {
	t.Parallel()

	expectedCommandString := "helm version"

	actualCommand := checkHelmInstalledCommand(
		&command.RunOptions{DryRun: true},
	)

	command.ExpectedCommandStringEqualsActualCommand(
		t,
		expectedCommandString,
		actualCommand,
	)
}

func TestHelmTemplateCommandWithDigest(t *testing.T) {
	t.Parallel()

	digest := "sha256:" + strings.Repeat("a", 64)

	output := helmTemplateCommand(
		"demo-api", "core", "values.yaml", "test", "deployment", "build-tag", digest,
		"core", "commit", false, &command.RunOptions{DryRun: true},
	)
	if command.IsError(output) || !strings.Contains(output.CommandString, "--set-string image.digest="+digest) {
		t.Fatalf("template must receive the digest used by helm upgrade: %+v", output)
	}
}

func TestHelmDeployCommand1(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "false") // Reset GITHUB_ACTIONS env var so tests don't fail in GitHub Actions

	const (
		systemName      = "core"
		helmValuesFile  = ".github/deploy/values.yaml"
		applicationName = "demo-api"
		environment     = "dev"
		workloadType    = "deployment"
		imageTag        = "v12"
		imageDigest     = "sha256:1234567890"
		repositoryName  = "core"
		commitHash      = "123456"
	)

	expectedCommandString := strings.Join(
		[]string{
			"helm",
			"upgrade",
			"--debug",
			"--install",
			"-n",
			systemName,
			"-f",
			helmValuesFile,
			applicationName,
			"oci://ghcr.io/3lvia/charts/elvia-" + workloadType,
			"--set-string",
			"environment=" + environment,
			"--set-string",
			"labels.repositoryName=" + repositoryName,
			"--set-string",
			"labels.commitHash=\"" + commitHash + "\"",
			"--set-string",
			"image.tag=" + imageTag,
			"--set-string",
			"image.digest=" + imageDigest,
		},
		" ",
	)

	actualCommand := helmDeployCommand(
		applicationName,
		systemName,
		helmValuesFile,
		environment,
		workloadType,
		imageTag,
		imageDigest,
		repositoryName,
		commitHash,
		false,
		false,
		&command.RunOptions{DryRun: true},
	)

	command.ExpectedCommandStringEqualsActualCommand(
		t,
		expectedCommandString,
		actualCommand,
	)
}

func TestHelmDeployCommand2(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "false") // Reset GITHUB_ACTIONS env var so tests don't fail in GitHub Actions

	const (
		systemName      = "core"
		helmValuesFile  = ".github/deploy/values.yaml"
		applicationName = "demo-api"
		environment     = "prod"
		workloadType    = "statefulset"
		imageTag        = "v420"
		imageDigest     = "sha256:abcdef"
		repositoryName  = "core-not-monorepo"
		commitHash      = "abcdef"
	)

	expectedCommandString := strings.Join(
		[]string{
			"helm",
			"upgrade",
			"--debug",
			"--install",
			"-n",
			systemName,
			"-f",
			helmValuesFile,
			applicationName,
			"oci://ghcr.io/3lvia/charts/elvia-" + workloadType,
			"--set-string",
			"environment=" + environment,
			"--set-string",
			"labels.repositoryName=" + repositoryName,
			"--set-string",
			"labels.commitHash=\"" + commitHash + "\"",
			"--set-string",
			"image.tag=" + imageTag,
			"--set-string",
			"image.digest=" + imageDigest,
		},
		" ",
	)

	actualCommand := helmDeployCommand(
		applicationName,
		systemName,
		helmValuesFile,
		environment,
		workloadType,
		imageTag,
		imageDigest,
		repositoryName,
		commitHash,
		false,
		false,
		&command.RunOptions{DryRun: true},
	)

	command.ExpectedCommandStringEqualsActualCommand(
		t,
		expectedCommandString,
		actualCommand,
	)
}

func TestHelmDeployCommand3(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "false") // Reset GITHUB_ACTIONS env var so tests don't fail in GitHub Actions

	const (
		systemName      = "core"
		helmValuesFile  = ".github/deploy/values.yaml"
		applicationName = "demo-api"
		environment     = "prod"
		workloadType    = "job"
		imageTag        = "v420"
		imageDigest     = "sha256:abcdef"
		repositoryName  = "core-not-monorepo"
		commitHash      = "abcdef"
	)

	expectedCommandString := strings.Join(
		[]string{
			"helm",
			"upgrade",
			"--debug",
			"--install",
			"-n",
			systemName,
			"-f",
			helmValuesFile,
			applicationName,
			"oci://ghcr.io/3lvia/charts/elvia-" + workloadType,
			"--set-string",
			"environment=" + environment,
			"--set-string",
			"labels.repositoryName=" + repositoryName,
			"--set-string",
			"labels.commitHash=\"" + commitHash + "\"",
			"--set-string",
			"image.tag=" + imageTag,
			"--set-string",
			"image.digest=" + imageDigest,
		},
		" ",
	)

	actualCommand := helmDeployCommand(
		applicationName,
		systemName,
		helmValuesFile,
		environment,
		workloadType,
		imageTag,
		imageDigest,
		repositoryName,
		commitHash,
		false,
		false,
		&command.RunOptions{DryRun: true},
	)

	command.ExpectedCommandStringEqualsActualCommand(
		t,
		expectedCommandString,
		actualCommand,
	)
}

func TestHelmDeployCommand4(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "false") // Reset GITHUB_ACTIONS env var so tests don't fail in GitHub Actions

	const (
		systemName      = "core"
		helmValuesFile  = ".github/deploy/values.yaml"
		applicationName = "demo-api"
		environment     = "prod"
		workloadType    = "daemonset"
		imageTag        = "v420"
		imageDigest     = "sha256:abcdef"
		repositoryName  = "core-not-monorepo"
		commitHash      = "abcdef"
	)

	commandOutput := helmDeployCommand(
		applicationName,
		systemName,
		helmValuesFile,
		environment,
		workloadType,
		imageTag,
		imageDigest,
		repositoryName,
		commitHash,
		false,
		false,
		&command.RunOptions{DryRun: true},
	)

	if !command.IsError(commandOutput) {
		t.Errorf("Expected error, got %s", commandOutput)
	}
}

func TestHelmDeployCommand5(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "false") // Reset GITHUB_ACTIONS env var so tests don't fail in GitHub Actions

	const (
		systemName      = "core"
		helmValuesFile  = ".github/deploy/values.yaml"
		applicationName = "demo-api"
		environment     = "prod"
		workloadType    = "deployment"
		imageTag        = ""
		imageDigest     = "sha256:abcdef"
		repositoryName  = "iss-demo-api"
		commitHash      = "abcdef"
	)

	expectedCommandString := strings.Join(
		[]string{
			"helm",
			"upgrade",
			"--debug",
			"--install",
			"-n",
			systemName,
			"-f",
			helmValuesFile,
			applicationName,
			"oci://ghcr.io/3lvia/charts/iss-" + workloadType,
			"--set-string",
			"environment=" + environment,
			"--set-string",
			"labels.repositoryName=" + repositoryName,
			"--set-string",
			"labels.commitHash=\"" + commitHash + "\"",
			"--set-string",
			"image.digest=" + imageDigest,
		},
		" ",
	)

	actualCommand := helmDeployCommand(
		applicationName,
		systemName,
		helmValuesFile,
		environment,
		workloadType,
		imageTag,
		imageDigest,
		repositoryName,
		commitHash,
		false,
		true,
		&command.RunOptions{DryRun: true},
	)

	command.ExpectedCommandStringEqualsActualCommand(
		t,
		expectedCommandString,
		actualCommand,
	)
}

func TestHelmDeployCommand6(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "false") // Reset GITHUB_ACTIONS env var so tests don't fail in GitHub Actions

	const (
		systemName      = "core"
		helmValuesFile  = ".github/deploy/values.yaml"
		applicationName = "demo-api"
		environment     = "prod"
		workloadType    = "statefulset"
		imageTag        = "v420"
		imageDigest     = "sha256:abcdef"
		repositoryName  = "iss-demo-api"
		commitHash      = "abcdef"
	)

	commandOutput := helmDeployCommand(
		applicationName,
		systemName,
		helmValuesFile,
		environment,
		workloadType,
		imageTag,
		imageDigest,
		repositoryName,
		commitHash,
		false,
		true,
		&command.RunOptions{DryRun: true},
	)

	if !command.IsError(commandOutput) {
		t.Errorf("Expected error, got %s", commandOutput)
	}
}

func TestHelmDeployCommandWithGitHubActionsEnv(t *testing.T) {
	const (
		systemName      = "core"
		helmValuesFile  = ".github/deploy/values.yaml"
		applicationName = "demo-api"
		environment     = "dev"
		workloadType    = "deployment"
		imageTag        = "v12"
		imageDigest     = "sha256:1234567890"
		repositoryName  = "core"
		commitHash      = "123456"
	)

	expectedCommandString := strings.Join(
		[]string{
			"helm",
			"upgrade",
			"--debug",
			"--install",
			"-n",
			systemName,
			"-f",
			helmValuesFile,
			applicationName,
			"oci://ghcr.io/3lvia/charts/elvia-" + workloadType,
			"--set-string",
			"environment=" + environment,
			"--set-string",
			"labels.repositoryName=" + repositoryName,
			"--set-string",
			"labels.commitHash=\"" + commitHash + "\"",
			"--set-string",
			"image.tag=" + imageTag,
			"--set-string",
			"image.digest=" + imageDigest,
			"--set-string",
			"labels.deployedBy=github-actions",
		},
		" ",
	)

	t.Setenv("GITHUB_ACTIONS", "true")

	actualCommand := helmDeployCommand(
		applicationName,
		systemName,
		helmValuesFile,
		environment,
		workloadType,
		imageTag,
		imageDigest,
		repositoryName,
		commitHash,
		false,
		false,
		&command.RunOptions{DryRun: true},
	)

	command.ExpectedCommandStringEqualsActualCommand(
		t,
		expectedCommandString,
		actualCommand,
	)
}

func TestHelmTemplateCommand(t *testing.T) {
	t.Parallel()

	expectedCommandString := strings.Join(
		[]string{
			"helm",
			"template",
			"-n",
			"core",
			"-f",
			".github/deploy/values.yaml",
			"demo-api",
			"oci://ghcr.io/3lvia/charts/elvia-deployment",
			"--set-string",
			"environment=dev",
			"--set-string",
			"labels.repositoryName=core",
			"--set-string",
			"labels.commitHash=\"123456\"",
			"--set-string",
			"image.tag=v12",
		},
		" ",
	)

	actualCommand := helmTemplateCommand(
		"demo-api",
		"core",
		".github/deploy/values.yaml",
		"dev",
		"deployment",
		"v12",
		"",
		"core",
		"123456",
		false,
		&command.RunOptions{DryRun: true},
	)

	command.ExpectedCommandStringEqualsActualCommand(
		t,
		expectedCommandString,
		actualCommand,
	)
}
