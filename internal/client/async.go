package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func pause(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// WaitFor polls immediately, then backs off to one read every five seconds.
// Errors are terminal. Each caller decides whether a 404 means pending,
// success or failure for its particular operation.
func (c *Client) WaitFor(ctx context.Context, ready func() (bool, error)) error {
	return c.WaitForTimeout(ctx, 10*time.Minute, func(context.Context) (bool, error) { return ready() })
}

// WaitForTimeout gives slow operations their own deadline. Pass the scoped
// context to each read so a stalled request cannot outlive this deadline.
func (c *Client) WaitForTimeout(ctx context.Context, timeout time.Duration, ready func(context.Context) (bool, error)) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for delay := c.pollInterval; ; delay = min(2*delay, 5*time.Second) {
		if err := ctx.Err(); err != nil {
			return err
		}
		ok, err := ready(ctx)
		if err != nil || ok {
			return err
		}
		if err := pause(ctx, delay); err != nil {
			return err
		}
	}
}

// CreateAndFind issues exactly one POST. When Forge only acknowledges the
// request, wait for a unique new item that matches the requested attributes.
// An existing item with the same natural key must never be adopted.
func (c *Client) CreateAndFind(ctx context.Context, path string, body any, match func(RawResource) (bool, error)) (string, error) {
	// Two simultaneous requests with indistinguishable natural keys must
	// never claim each other's IDs. A lock covers the baseline, the POST and
	// readback. Different collections remain independent and cancellation can
	// interrupt a caller waiting for a slow asynchronous creation.
	collection, _, _ := strings.Cut(path, "?")
	lock, _ := c.creationLocks.LoadOrStore(collection, make(chan struct{}, 1))
	gate := lock.(chan struct{})
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	before, err := c.List(ctx, path)
	if err != nil {
		return "", fmt.Errorf("listing existing resources before creation: %w", err)
	}
	existing := make(map[string]bool, len(before))
	for _, item := range before {
		if item.ID == "" {
			return "", errors.New("missing identifier in existing Forge collection")
		}
		existing[item.ID] = true
	}
	id, err := c.Write(ctx, http.MethodPost, path, body, nil)
	if err != nil {
		return "", err
	}
	if id != "" {
		if existing[id] {
			return "", errors.New("the Forge response contained an existing identifier after creation. Inspect the resource before importing it")
		}
		return id, nil
	}
	err = c.WaitFor(ctx, func() (bool, error) {
		after, err := c.List(ctx, path)
		if err != nil {
			return false, err
		}
		for _, item := range after {
			if item.ID == "" {
				return false, errors.New("missing identifier in updated Forge collection")
			}
			if existing[item.ID] {
				continue
			}
			ok, err := match(item)
			if err != nil {
				return false, err
			}
			if !ok {
				continue
			}
			if id != "" && item.ID != id {
				return false, errors.New("multiple new Forge resources match the request")
			}
			id = item.ID
		}
		return id != "", nil
	})
	if err != nil {
		return "", fmt.Errorf("the API accepted creation but the new resource could not be identified. Check Forge and import it before retrying: %w", err)
	}
	return id, nil
}

// DeleteAndWait is for resources whose DELETE and single-resource GET share
// the same path. On an asynchronous 202, only a 404 confirms removal.
func (c *Client) DeleteAndWait(ctx context.Context, path string) error {
	itemPath, _, _ := strings.Cut(path, "?")
	return c.DeleteAndWaitAt(ctx, path, itemPath)
}

// DeleteAndWaitAt confirms an asynchronous deletion at a separate canonical
// single-resource read path, as required for org-scoped site reads.
func (c *Client) DeleteAndWaitAt(ctx context.Context, path, itemPath string) error {
	_, status, err := c.do(ctx, http.MethodDelete, path, nil)
	if NotFound(err) {
		return nil
	}
	if err != nil || status != http.StatusAccepted {
		return err
	}
	return c.WaitUntilGone(ctx, itemPath)
}

// WaitUntilGone polls an item's canonical read endpoint. Some operations,
// such as removing a domain, finish asynchronously even after a 204.
func (c *Client) WaitUntilGone(ctx context.Context, itemPath string) error {
	return c.WaitFor(ctx, func() (bool, error) {
		_, err := c.GetResource(ctx, itemPath)
		if NotFound(err) {
			return true, nil
		}
		return false, err
	})
}
