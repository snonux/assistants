package browse

import (
	"context"
	"errors"
	"fmt"
)

// ReconcileBots removes browsers whose profiles have gone. The daemon
// is the inventory, so no failed-close queue has to survive a restart.
func (s *Service) ReconcileBots(ctx context.Context, exists func(string) (bool, error)) error {
	ids, err := s.Daemon.botIDs(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return errors.Join(append(errs, ctx.Err())...)
		}
		present, err := exists(id)
		if err == nil && !present {
			s.forgetBot(id)
			err = s.Daemon.CloseBot(ctx, id)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("browser for bot %q: %w", id, err))
		}
	}
	return errors.Join(errs...)
}
