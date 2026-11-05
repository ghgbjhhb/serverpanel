package master

import (
	"errors"
	"time"
)

// SQLite has a single writer. A competing maintenance/read transaction can
// occasionally return SQLITE_BUSY or SQLITE_LOCKED even with busy_timeout.
// Retry only those two SQLite result families, and retry the entire transaction
// (never a statement within an open failed transaction).
func isSQLiteWriteContention(err error) bool {
	var coded interface{ Code() int }
	if !errors.As(err, &coded) {
		return false
	}
	switch coded.Code() & 0xff {
	case 5, 6: // SQLITE_BUSY, SQLITE_LOCKED (including extended result codes)
		return true
	default:
		return false
	}
}

func retrySQLiteWrite(operation func() error) error {
	delays := [...]time.Duration{25 * time.Millisecond, 75 * time.Millisecond}
	for _, delay := range delays {
		err := operation()
		if err == nil || !isSQLiteWriteContention(err) {
			return err
		}
		time.Sleep(delay)
	}
	// Limit the retries: persistent contention must remain visible through
	// the existing health counters and error logging.
	return operation()
}
