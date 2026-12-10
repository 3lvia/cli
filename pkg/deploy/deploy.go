package deploy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/3lvia/cli/pkg/auth"
	"github.com/3lvia/cli/pkg/command"
	"github.com/3lvia/cli/pkg/shared"
	"github.com/3lvia/cli/pkg/style"
	"github.com/3lvia/cli/pkg/utils"
	"github.com/urfave/cli/v3"
)

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:      "deploy",
		Aliases:   []string{"d"},
		Usage:     "Deploy an application to a one of Atlas' Kubernetes clusters.",
		UsageText: "3lv deploy [options] <application-name>",
		Hidden:    true,
		Flags: []cli.Flag{
			shared.SystemNameFlag(
				"The name of the system (Kubernetes namespace) to deploy to.",
			),
			shared.RuntimeCloudProviderFlag(),
			shared.HelmValuesFileFlag(),
			&cli.StringFlag{
				Name:    "image-tag",
				Aliases: []string{"i"},
				Usage:   "The image tag to deploy.",
			},
			&cli.StringFlag{
				Name: "image-digest",
				Usage: "The image digest (sha256:...) to pin the Deployment to, in addition to the tag. " +
					"When empty, 3lv resolves it from Azure Container Registry (see --resolve-image-digest).",
				Sources: cli.EnvVars("3LV_IMAGE_DIGEST"),
			},
			&cli.BoolFlag{
				Name: "resolve-image-digest",
				Usage: "Resolve the digest of the Deployment image from Azure Container Registry when " +
					"--image-digest is not set. Pinning by digest keeps the Deployment template identical to " +
					"what admission webhooks (e.g. sigstore policy-controller) write on ReplicaSets, which " +
					"otherwise causes an endless ReplicaSet rollout loop. Best effort: deploys by tag on failure.",
				Value:   true,
				Sources: cli.EnvVars("3LV_RESOLVE_IMAGE_DIGEST"),
			},
			&cli.StringFlag{
				Name:    "environment",
				Aliases: []string{"e"},
				Usage:   "The environment to deploy to: sandbox, dev, kptest, test or prod",
				Value:   "dev",
				Action: func(_ context.Context, _ *cli.Command, environment string) error {
					allowedEnvironments := []string{"sandbox", "dev", "kptest", "test", "prod"}
					if !slices.Contains(allowedEnvironments, environment) {
						return cli.Exit(fmt.Sprintf("Invalid environment provided: must be one of %v", allowedEnvironments), 1)
					}

					return nil
				},
			},
			&cli.StringFlag{
				Name:    "workload-type",
				Aliases: []string{"w"},
				Usage:   "The Kubernetes workload type to use: deployment, statefulset, cronjob or job",
				Value:   "deployment",
				Action: func(_ context.Context, _ *cli.Command, workloadType string) error {
					allowedWorkloadTypes := []string{"deployment", "statefulset", "job", "cronjob"}
					if !slices.Contains(allowedWorkloadTypes, workloadType) {
						return cli.Exit(fmt.Sprintf("Invalid workload type provided: must be one of %v", allowedWorkloadTypes), 1)
					}

					return nil
				},
			},
			&cli.StringFlag{
				Name:        "commit-hash",
				Aliases:     []string{"c"},
				Usage:       "The commit hash of the commit being deployed. Used for deployment annotations.",
				DefaultText: "latest commit hash of the repository the command is run in",
			},
			&cli.StringFlag{
				Name:        "commit-message",
				Aliases:     []string{"m"},
				Usage:       "The commit message of the commit being deployed. Used for deployment annotations.",
				DefaultText: "latest commit message of the repository the command is run in",
			},
			&cli.StringFlag{
				Name:        "repository-name",
				Aliases:     []string{"n"},
				Usage:       "Name of the repository the code of the application is stored in. Used for deployment annotations.",
				DefaultText: "name of the repository the command is run in",
			},
			&cli.BoolFlag{
				Name:    "dry-run",
				Aliases: []string{"D"},
				Usage:   "Simulate the deployment without actually deploying.",
				Sources: cli.EnvVars("3LV_DRY_RUN"),
			},
			&cli.StringFlag{
				Name:    "azure-tenant-id",
				Usage:   "The AKS tenant ID to use",
				Sources: cli.EnvVars("3LV_AZURE_TENANT_ID"),
			},
			&cli.StringFlag{
				Name: "azure-client-id",
				Usage: "The client ID to use when authenticating with the registry." +
					" Must be combined with --azure-federated-token.",
				Sources: cli.EnvVars("3LV_AZURE_CLIENT_ID"),
			},
			&cli.StringFlag{
				Name: "azure-federated-token",
				Usage: "The federated token to use when authenticating with the Azure Container Registry." +
					" Must be combined with --client-id.",
				Sources: cli.EnvVars("3LV_AZURE_FEDERATED_TOKEN"),
			},
			&cli.StringFlag{
				Name:    "aks-subscription-id",
				Usage:   "Subscription ID of the AKS cluster to deploy to.",
				Sources: cli.EnvVars("3LV_AKS_SUBSCRIPTION_ID"),
			},
			&cli.StringFlag{
				Name:    "aks-cluster-name",
				Usage:   "Name of the AKS cluster to deploy to.",
				Sources: cli.EnvVars("3LV_AKS_CLUSTER_NAME"),
			},
			&cli.StringFlag{
				Name:    "aks-resource-group-name",
				Usage:   "Resource group name of the AKS cluster to deploy to.",
				Sources: cli.EnvVars("3LV_AKS_RESOURCE_GROUP_NAME"),
			},
			&cli.StringFlag{
				Name:    "gke-project-id",
				Usage:   "Project ID of the GKE cluster to deploy to.",
				Sources: cli.EnvVars("3LV_GKE_PROJECT_ID"),
			},
			&cli.StringFlag{
				Name:    "gke-cluster-name",
				Usage:   "Name of the GKE cluster to deploy to.",
				Sources: cli.EnvVars("3LV_GKE_CLUSTER_NAME"),
			},
			&cli.StringFlag{
				Name:    "gke-cluster-location",
				Usage:   "Location of the GKE cluster to deploy to.",
				Hidden:  true,
				Sources: cli.EnvVars("3LV_GKE_CLUSTER_LOCATION"),
			},
			&cli.BoolFlag{
				Name:    "add-deployment-annotation",
				Usage:   "Add a deployment annotation to Grafana. Requires --grafana-url and --grafana-api-key to be set.",
				Sources: cli.EnvVars("3LV_ADD_DEPLOYMENT_ANNOTATION"),
			},
			&cli.StringFlag{
				Name:    "grafana-url",
				Usage:   "The Grafana URL to use for deployment annotations.",
				Sources: cli.EnvVars("3LV_GRAFANA_URL"),
			},
			&cli.StringFlag{
				Name:    "grafana-api-key",
				Usage:   "The Grafana API key to use for deployment annotations.",
				Sources: cli.EnvVars("3LV_GRAFANA_API_KEY"),
			},
			&cli.StringFlag{
				Name:  "run-id",
				Usage: "The GitHub Actions run ID to use for deployment annotations.",
			},
			&cli.BoolFlag{
				Name:    "allow-deploy",
				Hidden:  true,
				Sources: cli.EnvVars("CI"),
			},
		},
		Action: Deploy,
	}
	cmd.Flags = append(cmd.Flags, deployedTagFlags()...)

	return cmd
}

//nolint:nonamedreturns // Propagate deferred credential cleanup errors.
func Deploy(ctx context.Context, c *cli.Command) (result error) {
	if c.NArg() <= 0 {
		cli.ShowSubcommandHelpAndExit(c, 1)
	}

	if !c.Bool("allow-deploy") {
		return cli.Exit("Deploy command is disabled when not running 3lv from GitHub Actions.", 1)
	}

	applicationName := c.Args().First()
	if applicationName == "" {
		return cli.Exit("Application name not provided.", 1)
	}

	config, err := shared.GetConfig()
	if err != nil {
		style.PrintWarning(err.Error() + "\n")
	}

	configForApplication, err := config.GetConfigForApplication(applicationName)
	if !config.IsEmpty() && err != nil { // Ignore error if config is empty, will default to flags.
		style.PrintWarning(err.Error() + "\n")
	}

	systemName := utils.FirstNonEmpty(c.String("system-name"), config.System)
	helmValuesFile := func() string {
		if c.IsSet("helm-values-file") {
			return c.String("helm-values-file")
		}

		return configForApplication.HelmValuesFile
	}()
	imageTag := c.String("image-tag")
	imageDigest := c.String("image-digest")

	commitHash, err := utils.ResolveCommitHash(c.String("commit-hash"))
	if err != nil {
		return cli.Exit(err, 1)
	}

	repositoryName, err := utils.ResolveRepositoryName(c.String("repository-name"))
	if err != nil {
		return cli.Exit(err, 1)
	}

	addDeploymentAnnotation := c.Bool("add-deployment-annotation")

	commitMessage, err := utils.ResolveCommitMessage(c.String("commit-message"))
	if err != nil && addDeploymentAnnotation {
		return cli.Exit(err, 1)
	}

	grafanaURL := c.String("grafana-url")
	grafanaAPIKey := c.String("grafana-api-key")

	if addDeploymentAnnotation && (grafanaURL == "" || grafanaAPIKey == "") {
		return cli.Exit("Grafana URL and API key must be set when adding a deployment annotation.", 1)
	}

	environment := strings.ToLower(c.String("environment"))
	workloadType := strings.ToLower(c.String("workload-type"))
	runtimeCloudProvider := strings.ToLower(c.String("runtime-cloud-provider"))
	dryRun := c.Bool("dry-run")
	runID := c.String("run-id")

	if checkKubectlInstalledOutput := checkKubectlInstalledCommand(nil); command.IsError(checkKubectlInstalledOutput) {
		return cli.Exit(fmt.Errorf("kubectl is not installed: %w", checkKubectlInstalledOutput.Error), 1)
	}

	if checkHelmInstalledOutput := checkHelmInstalledCommand(nil); command.IsError(checkHelmInstalledOutput) {
		return cli.Exit(fmt.Errorf("helm is not installed: %w", checkHelmInstalledOutput.Error), 1)
	}

	err = setupKubernetes(c, runtimeCloudProvider, environment)
	if err != nil {
		return cli.Exit(err, 1)
	}

	useISSChart := runtimeCloudProvider == "iss"

	markers, cleanup, err := prepareDeploymentMarkers(ctx, c, applicationName, systemName, helmValuesFile,
		environment, runtimeCloudProvider, workloadType, imageTag, imageDigest, repositoryName, commitHash)
	if err != nil {
		return cli.Exit(fmt.Errorf("could not prepare deployment markers before Helm deployment: %w", err), 1)
	}
	defer cleanupDeploymentMarkers(cleanup, &result)

	if markers != nil {
		imageDigest = markers.digest
		imageTag = markers.helmImageTag
	} else {
		imageDigest = deploymentImageDigest(
			imageDigest,
			c.Bool("resolve-image-digest"),
			workloadType,
			runtimeCloudProvider,
			applicationName,
			systemName,
			helmValuesFile,
			environment,
			imageTag,
			repositoryName,
			commitHash,
			useISSChart,
		)
	}

	if helmDeployOutput := retryWhileHelmReleaseLocked(
		func() command.Output {
			return helmDeployCommand(
				applicationName,
				systemName,
				helmValuesFile,
				environment,
				workloadType,
				imageTag,
				imageDigest,
				repositoryName,
				commitHash,
				dryRun,
				useISSChart,
				nil,
			)
		},
		helmLockRetryInterval,
		helmLockMaxWait,
		time.Sleep,
	); command.IsError(helmDeployOutput) {
		if !dryRun {
			// If the deployment failed, we still want to post the Grafana annotation,
			// but we add a failure message to the annotation.
			if err := addGrafanaDeploymentAnnotation(
				ctx,
				false,
				applicationName,
				systemName,
				environment,
				runtimeCloudProvider,
				repositoryName,
				commitMessage,
				grafanaURL,
				grafanaAPIKey,
				&PostGrafanaAnnotationOptions{
					RunID: runID,
				},
			); err != nil {
				return cli.Exit(
					fmt.Errorf("Failed to deploy Helm chart %w and post Grafana annotation: %w", helmDeployOutput.Error, err),
					1,
				)
			}
		}

		return cli.Exit(fmt.Errorf("Failed to deploy Helm chart: %w", helmDeployOutput.Error), 1)
	}

	if err := waitForDeploymentRollout(applicationName, systemName, workloadType); err != nil {
		return cli.Exit(err, 1)
	}

	if markers != nil {
		if err := markers.update(ctx); err != nil {
			return cli.Exit(fmt.Errorf(
				"deployment succeeded, but setting deployed tags failed (history may be partially rotated): %w", err,
			), 1)
		}
	}

	if err := printDeploymentEvents(systemName, applicationName); err != nil {
		return cli.Exit(err, 1)
	}

	if addDeploymentAnnotation && !dryRun {
		if err := addGrafanaDeploymentAnnotation(
			ctx,
			true,
			applicationName,
			systemName,
			environment,
			runtimeCloudProvider,
			repositoryName,
			commitMessage,
			grafanaURL,
			grafanaAPIKey,
			&PostGrafanaAnnotationOptions{
				RunID: runID,
			},
		); err != nil {
			return cli.Exit(fmt.Errorf("Failed to post Grafana annotation: %w", err), 1)
		}
	}

	return nil
}

func cleanupDeploymentMarkers(cleanup func() error, result *error) {
	if cleanup != nil {
		if err := cleanup(); err != nil {
			*result = cli.Exit(errors.Join(*result, fmt.Errorf("could not remove temporary ACR credentials: %w", err)), 1)
		}
	}
}

func waitForDeploymentRollout(applicationName, systemName, workloadType string) error {
	// Jobs and CronJobs do not have a rollout status.
	if workloadType == "job" || workloadType == "cronjob" {
		return nil
	}

	return kubectlRolloutStatusCommand(applicationName, systemName, workloadType, nil).Error
}

func printDeploymentEvents(systemName, applicationName string) error {
	output := kubectlGetEventsCommand(systemName, nil)
	if command.IsError(output) {
		return output.Error
	}

	for event := range strings.SplitSeq(output.Output, "\n") {
		if strings.Contains(event, applicationName) {
			log.Print(event)
		}
	}

	return nil
}

func checkKubectlInstalledCommand(
	runOptions *command.RunOptions,
) command.Output {
	return command.Run(
		*exec.Command(
			"kubectl",
			"version",
			"--client",
			"true",
		),
		runOptions,
	)
}

func kubectlRolloutStatusCommand(
	applicationName string,
	systemName string,
	workloadType string,
	runOptions *command.RunOptions,
) command.Output {
	return command.Run(
		*exec.Command(
			"kubectl",
			"rollout",
			"status",
			"-n",
			systemName,
			workloadType+"/"+applicationName,
		),
		runOptions,
	)
}

func kubectlGetEventsCommand(
	systemName string,
	runOptions *command.RunOptions,
) command.Output {
	return command.Run(
		*exec.Command(
			"kubectl",
			"get",
			"events",
			"-n",
			systemName,
			"--sort-by",
			".lastTimestamp",
		),
		runOptions,
	)
}

func setupKubernetes(
	c *cli.Command,
	runtimeCloudProvider string,
	environment string,
) error {
	if runtimeCloudProvider == "aks" {
		return setupAKS(
			utils.StringWithDefault(
				c.String("azure-tenant-id"),
				auth.ElviaTenantID,
			),
			environment,
			&SetupAKSOptions{
				SubscriptionID:    c.String("aks-subscription-id"),
				ClusterName:       c.String("aks-cluster-name"),
				ResourceGroupName: c.String("aks-resource-group-name"),
				AzLoginOptions: &auth.AzLoginCommandOptions{
					ClientID:       c.String("azure-client-id"),
					FederatedToken: c.String("azure-federated-token"),
				},
			},
		)
	} else if runtimeCloudProvider == "gke" {
		return setupGKE(
			environment,
			&SetupGKEOptions{
				ProjectID:       c.String("gke-project-id"),
				ClusterName:     c.String("gke-cluster-name"),
				ClusterLocation: c.String("gke-cluster-location"),
			},
		)
	}

	return nil
}
