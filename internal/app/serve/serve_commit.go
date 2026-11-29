package serve

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/term-llm/term-llm/internal/app/serve/commitops"
	"github.com/term-llm/term-llm/internal/worktree"
)

type CommitRootCoordinator struct{}

func (CommitRootCoordinator) Acquire(ctx context.Context, root string) (func(), error) {
	main, mainErr := worktree.MainRepoRoot(root)
	checkout, checkoutErr := worktree.CheckoutRoot(root)
	if mainErr != nil {
		return nil, fmt.Errorf("resolve main checkout: %w", mainErr)
	}
	if checkoutErr != nil {
		return nil, fmt.Errorf("resolve active checkout: %w", checkoutErr)
	}
	main, mainErr = filepath.Abs(main)
	if mainErr != nil {
		return nil, fmt.Errorf("canonicalize main checkout: %w", mainErr)
	}
	checkout, checkoutErr = filepath.Abs(checkout)
	if checkoutErr != nil {
		return nil, fmt.Errorf("canonicalize active checkout: %w", checkoutErr)
	}
	if filepath.Clean(main) != filepath.Clean(checkout) {
		return func() {}, nil
	}
	release, blocked, err := processRootCheckoutLeases.tryAcquireMutation(root, false)
	if err != nil {
		return nil, err
	}
	if blocked != rootCheckoutMutationAvailable {
		return nil, commitops.ErrCheckoutBusy
	}
	return release, nil
}
