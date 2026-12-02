package deploy

import (
	"errors"
	"testing"
	"time"

	"github.com/3lvia/cli/pkg/command"
)

func lockedOutput() command.Output {
	return command.Output{
		Error:  errors.New("exit status 1"),
		Output: "Error: UPGRADE FAILED: another operation (install/upgrade/rollback) is in progress\n",
	}
}

func TestRetryWhileHelmReleaseLocked(t *testing.T) {
	t.Parallel()

	otherError := command.Output{
		Error:  errors.New("exit status 1"),
		Output: "Error: UPGRADE FAILED: template: invalid values\n",
	}
	success := command.Output{CommandString: "helm upgrade --install"}

	testCases := []struct {
		name         string
		outputs      []command.Output
		wantCalls    int
		wantError    bool
		wantSleptFor time.Duration
	}{
		{
			name:         "success first time",
			outputs:      []command.Output{success},
			wantCalls:    1,
			wantError:    false,
			wantSleptFor: 0,
		},
		{
			name:         "locked, then success",
			outputs:      []command.Output{lockedOutput(), lockedOutput(), success},
			wantCalls:    3,
			wantError:    false,
			wantSleptFor: 20 * time.Second,
		},
		{
			name:         "other error is not retried",
			outputs:      []command.Output{otherError},
			wantCalls:    1,
			wantError:    true,
			wantSleptFor: 0,
		},
		{
			name: "still locked after max wait",
			outputs: []command.Output{
				lockedOutput(), lockedOutput(), lockedOutput(), lockedOutput(), lockedOutput(),
			},
			// maxWait 30s / interval 10s: first try + 3 retries.
			wantCalls:    4,
			wantError:    true,
			wantSleptFor: 30 * time.Second,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			calls := 0

			var slept time.Duration

			output := retryWhileHelmReleaseLocked(
				func() command.Output {
					out := testCase.outputs[calls]
					calls++

					return out
				},
				10*time.Second,
				30*time.Second,
				func(d time.Duration) { slept += d },
			)

			if calls != testCase.wantCalls {
				t.Errorf("calls = %d, want %d", calls, testCase.wantCalls)
			}

			if command.IsError(output) != testCase.wantError {
				t.Errorf("error = %v, want error %v", output.Error, testCase.wantError)
			}

			if slept != testCase.wantSleptFor {
				t.Errorf("slept %s, want %s", slept, testCase.wantSleptFor)
			}
		})
	}
}

func TestIsHelmReleaseConflict(t *testing.T) {
	t.Parallel()

	failed := func(stderr string) command.Output {
		return command.Output{Error: errors.New("exit status 1"), Output: stderr}
	}

	testCases := []struct {
		name   string
		output command.Output
		want   bool
	}{
		{
			name:   "release locked by another operation",
			output: lockedOutput(),
			want:   true,
		},
		{
			// Seen twice in onetime-web (2026-11-10 and 2026-11-14).
			name:   "release already exists race",
			output: failed("Error: UPGRADE FAILED: release: already exists\n"),
			want:   true,
		},
		{
			// Seen with Helm 4.3.0 when two first installs of a release race.
			name:   "release already exists race without prefix",
			output: failed("Error: release: already exists\n"),
			want:   true,
		},
		{
			// Seen when two deploys of onetime-web started 0.2 seconds apart.
			name:   "release record read race",
			output: failed(`Error: UPGRADE FAILED: secrets "sh.helm.release.v1.web.v1415" not found` + "\n"),
			want:   true,
		},
		{
			name: "release record write race",
			output: failed(
				`Error: UPGRADE FAILED: create: failed to create: secrets "sh.helm.release.v1.web.v1415" already exists` + "\n",
			),
			want: true,
		},
		{
			name:   "release record race on first install",
			output: failed(`Error: INSTALLATION FAILED: secrets "sh.helm.release.v1.web.v1" already exists` + "\n"),
			want:   true,
		},
		{
			name:   "missing application secret is not a race",
			output: failed(`Error: UPGRADE FAILED: secrets "web-config" not found` + "\n"),
			want:   false,
		},
		{
			name:   "other upgrade error",
			output: failed("Error: UPGRADE FAILED: template: invalid values\n"),
			want:   false,
		},
		{
			name:   "success output mentioning the message",
			output: command.Output{Output: helmOperationInProgress},
			want:   false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			if got := isHelmReleaseConflict(testCase.output); got != testCase.want {
				t.Errorf("isHelmReleaseConflict() = %v, want %v", got, testCase.want)
			}
		})
	}
}
