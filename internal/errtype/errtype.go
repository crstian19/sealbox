// Package errtype names the cause of an error for the logs. Backend messages
// can quote keys, and keys carry secret ids, so the logs keep the type only.
package errtype

import (
	"errors"
	"fmt"
)

// Of returns the type of the innermost error in err's chain. Printing err
// itself with %T would name the wrapper, *fmt.wrapError.
func Of(err error) string {
	for next := errors.Unwrap(err); next != nil; next = errors.Unwrap(err) {
		err = next
	}
	return fmt.Sprintf("%T", err)
}
