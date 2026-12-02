package deploy

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/3lvia/cli/pkg/command"
	"github.com/3lvia/cli/pkg/style"
)

// helmOperationInProgress is what Helm reports when another install, upgrade or
// rollback holds the lock on the same release.
const helmOperationInProgress = "another operation (install/upgrade/rollback) is in progress"

// helmReleaseStorageRace matches the errors Helm gives when two deploys start
// so close together that neither has marked the release as pending yet. Both
// read the same last revision, and the second one then fails while reading or
// writing the release record (a Secret named sh.helm.release.v1.<release>.v<n>).
// Seen in practice (Helm 4.3.0, the version on the runners):
//
//	UPGRADE FAILED: release: already exists
//	UPGRADE FAILED: secrets "sh.helm.release.v1.web.v1415" not found
//	release: already exists (two first installs racing, no prefix)
//
// "release: already exists" is the storage driver's conflict error and only
// happens in a race; installing over a name in use gives "cannot re-use a name".
var helmReleaseStorageRace = regexp.MustCompile(
	`release: already exists|` +
		`(UPGRADE|INSTALLATION) FAILED: .*secrets? "sh\.helm\.release\.v1\.[^"]+" (not found|already exists)`,
)

const (
	helmLockRetryInterval = 10 * time.Second
	helmLockMaxWait       = 5 * time.Minute
)

// isHelmReleaseConflict reports whether a failed deploy collided with another
// deploy of the same release, and is safe to run again once that one is done.
func isHelmReleaseConflict(output command.Output) bool {
	if !command.IsError(output) {
		return false
	}

	text := output.Output + "\n" + output.Error.Error()

	return strings.Contains(text, helmOperationInProgress) || helmReleaseStorageRace.MatchString(text)
}

// retryWhileHelmReleaseLocked runs deploy, and while it fails because another
// deploy of the same release is running, waits and runs it again for up to maxWait.
//
// Two deploys of the same release can overlap, for example when several pull
// requests deploy to dev at the same time: their concurrency groups differ per
// ref, so GitHub Actions does not serialize them. The second deploy then fails
// at once, although waiting a few seconds would have been enough. A release that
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
		if !isHelmReleaseConflict(output) {
			return output
		}

		if waited+interval > maxWait {
			style.PrintError(fmt.Sprintf(
				"The Helm release still conflicts with another operation after waiting %s. "+
					"If no other deploy is running, the release is probably stuck; "+
					"check it with 'helm history' and roll back to the last deployed revision with 'helm rollback'.\n",
				waited,
			))

			return output
		}

		style.PrintInfo(fmt.Sprintf(
			"Another deploy of this Helm release is running, retrying in %s (waited %s of %s).\n",
			interval,
			waited,
			maxWait,
		))
		sleep(interval)
		waited += interval
	}
}
