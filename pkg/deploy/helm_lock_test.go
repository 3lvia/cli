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

func TestIsHelmOperationInProgress(t *testing.T) {
	t.Parallel()

	if !isHelmOperationInProgress(lockedOutput()) {
		t.Error("expected locked output to be detected")
	}

	if isHelmOperationInProgress(command.Output{Output: helmOperationInProgress}) {
		t.Error("output without error must not be treated as locked")
	}
}
