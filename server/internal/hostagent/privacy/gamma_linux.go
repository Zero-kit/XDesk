package privacy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

type gammaTable [][]uint16
type gammaTarget struct {
	read  func() (gammaTable, error)
	write func(gammaTable) error
}

func (t gammaTable) valid() bool {
	return len(t) == 3 && len(t[0]) > 0 && len(t[0]) <= 65536 && len(t[0]) == len(t[1]) && len(t[1]) == len(t[2])
}

func (t gammaTable) equal(other gammaTable) bool {
	return slices.EqualFunc(t, other, slices.Equal[[]uint16])
}

func (g gammaTarget) change(ctx context.Context, mode string, saved gammaTable) error {
	current, err := g.read()
	if err != nil {
		return err
	}
	if !saved.valid() || !current.valid() {
		return errors.New("invalid gamma channels")
	}
	zero := make([]uint16, len(current[0]))
	black := gammaTable{zero, zero, zero}
	desired := saved
	switch mode {
	case "blackout":
		if !current.equal(saved) {
			return errors.New("gamma changed since snapshot")
		}
		desired = black
	case "restore":
		// A compositor or user may have installed a newer calibration.
		if !current.equal(black) {
			return nil
		}
		if len(current[0]) != len(saved[0]) {
			return errors.New("gamma table size changed")
		}
	default:
		return fmt.Errorf("unknown gamma operation %q", mode)
	}
	if current.equal(desired) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := g.write(desired); err != nil {
		return err
	}
	actual, err := g.read()
	if err != nil {
		return err
	}
	if !actual.equal(desired) {
		return errors.New("display did not confirm gamma change")
	}
	return nil
}

type gammaRunner func(string, privacyUndo) (map[string]gammaTable, error)

func operateGamma(ctx context.Context, targets map[string]gammaTarget, mode string, undo privacyUndo) (map[string]gammaTable, error) {
	if mode == "snapshot" {
		out := make(map[string]gammaTable, len(targets))
		for key, target := range targets {
			lut, err := target.read()
			if err != nil {
				return nil, err
			}
			if !lut.valid() {
				return nil, fmt.Errorf("invalid gamma table for %s", key)
			}
			out[key] = lut
		}
		return out, nil
	}
	target, ok := targets[undo.Target]
	if !ok {
		return nil, fmt.Errorf("display %q not active", undo.Target)
	}
	var saved gammaTable
	if err := json.Unmarshal([]byte(undo.Value), &saved); err != nil {
		return nil, err
	}
	return nil, target.change(ctx, mode, saved)
}

// XGB's initial connection and reply waits cannot take a context. Bound the
// caller's wait and check cancellation again immediately before any write.
func timedGamma(run func(context.Context, string, privacyUndo) (map[string]gammaTable, error)) gammaRunner {
	return func(mode string, undo privacyUndo) (map[string]gammaTable, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		type result struct {
			tables map[string]gammaTable
			err    error
		}
		ch := make(chan result, 1)
		go func() { tables, err := run(ctx, mode, undo); ch <- result{tables, err} }()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case r := <-ch:
			return r.tables, r.err
		}
	}
}
