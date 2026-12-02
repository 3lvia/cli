package deploy

import (
	"fmt"
	"strings"
	"time"

	"github.com/3lvia/cli/pkg/command"
	"github.com/3lvia/cli/pkg/style"
)

// helmOperationInProgress is what Helm reports when another install, upgrade or
// rollback holds the lock on the same release.
const helmOperationInProgress = "another operation (install/upgrade/rollback) is in progress"

const (
	helmLockRetryInterval = 10 * time.Second
	helmLockMaxWait       = 5 * time.Minute
)

func isHelmOperationInProgress(output command.Output) bool {
	return command.IsError(output) &&
		(strings.Contains(output.Output, helmOperationInProgress) ||
			strings.Contains(output.Error.Error(), helmOperationInProgress))
}

// retryWhileHelmReleaseLocked runs deploy, and while Helm reports that another
// operation holds the release, waits and runs it again for up to maxWait.
//
// Two deploys of the same release can overlap, for example when several pull
// requests deploy to dev at the same time: their concurrency groups differ per
// ref, so GitHub Actions does not serialize them. The second deploy then fails
// at once, although waiting ~30 seconds would have been enough. A release that
// is stuck (e.g. a runner died mid-deploy) still fails after maxWait, with a
// message saying what to do.
func retryWhileHelmReleaseLocked(
	deploy func() command.Output,
	interval time.Duration,
	maxWait time.Duration,
	sleep func(time.Duration),
) command.Output {
	var waited time.Duration

	for {
		output := deploy()
		if !isHelmOperationInProgress(output) {
			return output
		}

		if waited+interval > maxWait {
			style.PrintError(fmt.Sprintf(
				"The Helm release is still locked by another operation after waiting %s. "+
					"If no other deploy is running, the release is probably stuck; "+
					"check it with 'helm history' and roll back to the last deployed revision with 'helm rollback'.\n",
				waited,
			))

			return output
		}

		style.PrintInfo(fmt.Sprintf(
			"Another Helm operation is in progress on this release, retrying in %s (waited %s of %s).\n",
			interval,
			waited,
			maxWait,
		))
		sleep(interval)
		waited += interval
	}
}
