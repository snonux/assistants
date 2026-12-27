package replica

import (
	"context"
	"errors"
	"io/fs"
	"log"
)

// Keep private object names out of Status and the replicated journal.
// Run compares consecutive passes under the same lock for both triggers.
type diagnostics struct {
	failure  string
	deferred map[string]string
}

func (d *diagnostics) failed(step string, err error) error {
	d.failure = reason(step, err)
	return err
}

// Dataset and transport errors may include document text or credentials.
// Only print known errors, never their wrappers.
func reason(step string, err error) string {
	for _, known := range []error{ErrOffline, ErrChanged, fs.ErrPermission, fs.ErrNotExist,
		context.Canceled, context.DeadlineExceeded, ErrInvalid} {
		if errors.Is(err, known) {
			return step + ": " + known.Error()
		}
	}
	return step
}

func (d diagnostics) logChanges(previous diagnostics) {
	if d.failure != "" && d.failure != previous.failure {
		log.Printf("sync: pass failed: %s", d.failure)
	}
	for k, why := range d.deferred {
		if previous.deferred[k] != why {
			log.Printf("sync: deferred %q (%s)", k, why)
		}
	}
}
