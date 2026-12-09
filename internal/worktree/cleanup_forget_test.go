package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestManagerForgetEligibility(t *testing.T) {
	t.Parallel()

	t.Run("healthy present metadata is refused", func(t *testing.T) {
		t.Parallel()
		_, root, _, created := cleanupFixture(t)
		_, err := testInventory(root).Forget(context.Background(), created.ID)
		if !errors.Is(err, ErrForgetRefused) {
			t.Fatalf("Forget error = %v, want ErrForgetRefused", err)
		}
		if _, err := os.Stat(created.MetadataPath); err != nil {
			t.Fatalf("healthy sidecar changed: %v", err)
		}
	})

	t.Run("invalid present metadata is forgotten", func(t *testing.T) {
		t.Parallel()
		_, root, _, created := cleanupFixture(t)
		if err := os.WriteFile(created.MetadataPath, []byte("{invalid"), 0o600); err != nil {
			t.Fatal(err)
		}
		result, err := testInventory(root).Forget(context.Background(), created.Path)
		if err != nil || !result.MetadataForgotten {
			t.Fatalf("Forget invalid result = %+v, err = %v", result, err)
		}
		assertPathMissing(t, created.MetadataPath)
		if _, err := os.Stat(created.Path); err != nil {
			t.Fatalf("Forget changed checkout: %v", err)
		}
	})

	t.Run("mismatched present metadata is forgotten", func(t *testing.T) {
		t.Parallel()
		_, root, _, created := cleanupFixture(t)
		metadata, err := ReadMetadata(created.MetadataPath)
		if err != nil {
			t.Fatal(err)
		}
		metadata.Path = filepath.Join(filepath.Dir(created.Path), "different-checkout")
		if err := WriteMetadata(created.MetadataPath, metadata); err != nil {
			t.Fatal(err)
		}
		result, err := testInventory(root).Forget(context.Background(), created.Path)
		if err != nil || !result.MetadataForgotten {
			t.Fatalf("Forget mismatched result = %+v, err = %v", result, err)
		}
		assertPathMissing(t, created.MetadataPath)
		if _, err := os.Stat(created.Path); err != nil {
			t.Fatalf("Forget changed checkout: %v", err)
		}
	})

	t.Run("valid metadata for a missing checkout is forgotten", func(t *testing.T) {
		t.Parallel()
		repo, root, _, created := cleanupFixture(t)
		gitRun(t, repo, "worktree", "remove", created.Path)
		result, err := testInventory(root).Forget(context.Background(), created.ID)
		if err != nil || !result.MetadataForgotten || result.CheckoutRemoved || result.BranchDeleted {
			t.Fatalf("Forget missing result = %+v, err = %v", result, err)
		}
		assertPathMissing(t, created.MetadataPath)
		gitRun(t, repo, "branch", "-D", created.Branch)
	})
}

func TestManagerPlainRemoveOfMissingCheckoutRequiresForget(t *testing.T) {
	t.Parallel()

	repo, root, _, created := cleanupFixture(t)
	gitRun(t, repo, "worktree", "remove", created.Path)

	_, err := testInventory(root).Remove(context.Background(), created.ID, RemoveOptions{})
	if !errors.Is(err, ErrWorktreeMissing) || !strings.Contains(err.Error(), "explicit metadata forgetting") {
		t.Fatalf("plain missing Remove error = %v, want explicit forget guidance", err)
	}
	if _, err := os.Stat(created.MetadataPath); err != nil {
		t.Fatalf("plain missing Remove changed metadata: %v", err)
	}
	gitRun(t, repo, "branch", "-D", created.Branch)
}

func TestManagerDeleteBranchRefusesExternallyMissingRegisteredCheckout(t *testing.T) {
	t.Parallel()

	_, root, _, created := cleanupFixture(t)
	if err := os.RemoveAll(created.Path); err != nil {
		t.Fatal(err)
	}

	_, err := testInventory(root).Remove(context.Background(), created.ID, RemoveOptions{DeleteBranch: true})
	if !errors.Is(err, ErrWorktreeMissing) || !strings.Contains(err.Error(), "remains registered") {
		t.Fatalf("Remove externally missing registered checkout error = %v", err)
	}
	if _, err := os.Stat(created.MetadataPath); err != nil {
		t.Fatalf("refused retry changed metadata: %v", err)
	}
}

func TestCreateRemoveAndForgetShareMutationLock(t *testing.T) {
	t.Parallel()

	repo := testRepository(t)
	root := filepath.Join(t.TempDir(), "worktrees")
	workflow := testWorkflow(root)
	removeTarget, err := workflow.Create(context.Background(), Request{ProjectLabel: "api", SourceCWD: repo, SessionID: "remove-target"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workflow.RemoveUnused(context.Background(), removeTarget) })

	forgetPath := filepath.Join(root, "api", "forget-target")
	if err := os.WriteFile(SidecarPath(forgetPath), []byte("{invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager := testInventory(root)

	entered := make(chan struct{})
	release := make(chan struct{})
	blockedCreate := testWorkflow(root)
	blockedCreate.writeMetadata = func(path string, metadata Metadata) error {
		close(entered)
		<-release
		return WriteMetadata(path, metadata)
	}
	type createOutcome struct {
		result Result
		err    error
	}
	createDone := make(chan createOutcome, 1)
	go func() {
		result, err := blockedCreate.Create(context.Background(), Request{ProjectLabel: "api", SourceCWD: repo, SessionID: "lock-holder"})
		createDone <- createOutcome{result: result, err: err}
	}()
	<-entered

	removeDone := make(chan error, 1)
	forgetDone := make(chan error, 1)
	go func() {
		_, err := manager.Remove(context.Background(), removeTarget.ID, RemoveOptions{})
		removeDone <- err
	}()
	go func() {
		_, err := manager.Forget(context.Background(), forgetPath)
		forgetDone <- err
	}()
	var (
		removeErr     error
		forgetErr     error
		removeArrived bool
		forgetArrived bool
	)
	select {
	case err := <-removeDone:
		removeErr, removeArrived = err, true
	case err := <-forgetDone:
		forgetErr, forgetArrived = err, true
	case <-time.After(50 * time.Millisecond):
	}
	close(release)

	created := <-createDone
	if created.err != nil {
		t.Fatalf("blocked Create: %v", created.err)
	}
	t.Cleanup(func() { _ = blockedCreate.RemoveUnused(context.Background(), created.result) })
	if !removeArrived {
		removeErr = <-removeDone
	}
	if !forgetArrived {
		forgetErr = <-forgetDone
	}
	if removeArrived || forgetArrived {
		t.Fatalf("mutation escaped create lock: remove arrived=%v err=%v; forget arrived=%v err=%v", removeArrived, removeErr, forgetArrived, forgetErr)
	}
	if removeErr != nil {
		t.Fatalf("serialized Remove: %v", removeErr)
	}
	if forgetErr != nil {
		t.Fatalf("serialized Forget: %v", forgetErr)
	}
	gitRun(t, repo, "branch", "-D", removeTarget.Branch)
}

func cleanupFixture(t *testing.T) (repo, root string, workflow *Workflow, result Result) {
	t.Helper()
	repo = testRepository(t)
	root = filepath.Join(t.TempDir(), "worktrees")
	workflow = testWorkflow(root)
	var err error
	result, err = workflow.Create(context.Background(), Request{ProjectLabel: "api", SourceCWD: repo, SessionID: "cleanup-source"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workflow.RemoveUnused(context.Background(), result) })
	return repo, root, workflow, result
}

func assertPathMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat %s = %v, want not exist", path, err)
	}
}

func TestPartialMutationErrorCarriesCause(t *testing.T) {
	t.Parallel()

	cause := errors.New("cause")
	err := &PartialMutationError{Err: cause}
	if !errors.Is(err, cause) || !strings.Contains(err.Error(), "completed partially") {
		t.Fatalf("PartialMutationError = %v", err)
	}
	if got := (&PartialMutationError{}).Error(); got == "" {
		t.Fatal("nil-cause partial error is empty")
	}
}
