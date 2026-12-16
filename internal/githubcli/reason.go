package githubcli

import (
	"context"
	"errors"
	"fmt"
)

// OperationError is an operation on GitHub that failed. Its text names the pull request that the
// operation was on; Reason leaves that out.
type OperationError struct {
	// PR is the number of the pull request, or zero when the operation was on none.
	PR int
	// Operation says what failed, as in "merging the PR". It doesn't give the PR's number.
	Operation string
	// Err is what went wrong.
	Err error
}

func (e *OperationError) Error() string {
	if e.PR == 0 {
		return fmt.Sprintf("%s: %v", e.Operation, e.Err)
	}
	return fmt.Sprintf("PR #%d: %s: %v", e.PR, e.Operation, e.Err)
}

func (e *OperationError) Unwrap() error {
	return e.Err
}

// Reason returns what went wrong in err, an error from a Client or one that wraps it: the operation
// that failed, then what gh or GitHub said. It leaves out the PR's number, for output that already
// says which PR it is about, and any operation inside the one that failed, such as the gh command.
func Reason(err error) string {
	failed, ok := errors.AsType[*OperationError](err)
	if !ok {
		return err.Error()
	}
	cause, inner := failed.Err, failed
	for errors.As(cause, &inner) {
		cause = inner.Err
	}
	if errors.Is(cause, context.DeadlineExceeded) {
		return failed.Operation + ": GitHub took too long to answer"
	}
	return failed.Operation + ": " + cause.Error()
}
