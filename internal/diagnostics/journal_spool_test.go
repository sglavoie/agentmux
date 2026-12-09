package diagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestJournalSpoolsOnLockTimeoutAndReconciles(t *testing.T) {
	t.Parallel()

	// This test exercises fallback and reconciliation rather than the precise
	// lock-wait budget. Leave enough scheduling headroom for the repository-wide
	// package gate while still forcing the held journal lock to time out.
	// Append is guarded only by append.lock, so that is the sidecar held here.
	journal, paths := testJournal(t, JournalOptions{LockTimeout: 100 * time.Millisecond})
	lockFile, err := os.OpenFile(filepath.Join(paths.JournalDir, "append.lock"), os.O_CREATE|os.O_RDWR, fileMode)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(lockFile.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if err := journal.Append(context.Background(), testEnvelope("spool", "fallback")); err != nil {
		t.Fatalf("Append should succeed through spool: %v", err)
	}
	spools, _ := filepath.Glob(filepath.Join(paths.SpoolDir, "journal-*.jsonl"))
	if len(spools) != 1 {
		t.Fatalf("spool files = %v, want one", spools)
	}
	_ = unix.Flock(int(lockFile.Fd()), unix.LOCK_UN)
	_ = lockFile.Close()

	report, err := journal.Maintain(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.ReconciledRecords != 1 || report.ReconciledFiles != 1 {
		t.Fatalf("maintenance report = %+v", report)
	}
	records, err := journal.Read(context.Background(), Selector{Stages: []string{"spool"}})
	if err != nil || len(records) != 1 || records[0].RequestID != "fallback" {
		t.Fatalf("reconciled records = %+v, err = %v", records, err)
	}
	spools, _ = filepath.Glob(filepath.Join(paths.SpoolDir, "journal-*.jsonl"))
	if len(spools) != 0 {
		t.Fatalf("spool files remain after reconciliation: %v", spools)
	}
}

func TestReconcileSpoolSkipsIdentityScanWhenSpoolEmpty(t *testing.T) {
	t.Parallel()

	journal, paths := testJournal(t, JournalOptions{})
	segment := filepath.Join(paths.JournalDir, "events-oversized.jsonl")
	file, err := os.OpenFile(segment, os.O_CREATE|os.O_WRONLY, fileMode)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(MaxSegmentBytes + 2); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	report, err := journal.ReconcileSpool(context.Background())
	if err != nil {
		t.Fatalf("empty-spool reconciliation read journal segment contents: %v", err)
	}
	if report.ReconciledRecords != 0 || report.ReconciledFiles != 0 || report.CorruptLines != 0 || len(report.QuarantinedFiles) != 0 || report.RotatedFiles != 0 || report.RemovedFiles != 0 || report.RemovedBytes != 0 {
		t.Fatalf("empty-spool reconciliation = %+v, want empty report", report)
	}
}

func TestAppendSpoolLockIsBounded(t *testing.T) {
	t.Parallel()

	journal, paths := testJournal(t, JournalOptions{LockTimeout: 20 * time.Millisecond})
	spoolPath := filepath.Join(paths.SpoolDir, fmt.Sprintf("journal-%d.jsonl", os.Getpid()))
	lockFile, err := os.OpenFile(spoolPath, os.O_CREATE|os.O_RDWR, fileMode)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(lockFile.Fd()), unix.LOCK_EX); err != nil {
		_ = lockFile.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := unix.Flock(int(lockFile.Fd()), unix.LOCK_UN); err != nil {
			t.Errorf("unlock spool fixture: %v", err)
		}
		if err := lockFile.Close(); err != nil {
			t.Errorf("close spool fixture: %v", err)
		}
	})

	started := time.Now()
	err = journal.appendSpool(context.Background(), []byte("{}\n"))
	elapsed := time.Since(started)
	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("appendSpool error = %v, want %v", err, ErrLockTimeout)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("appendSpool lock wait = %v, want a bounded wait", elapsed)
	}
}

func TestAppendSpoolAttemptsLockAfterSlowOpen(t *testing.T) {
	t.Parallel()

	for _, busy := range []bool{false, true} {
		t.Run(fmt.Sprintf("busy=%t", busy), func(t *testing.T) {
			t.Parallel()
			journal, paths := testJournal(t, JournalOptions{LockTimeout: time.Millisecond})
			spoolPath := filepath.Join(paths.SpoolDir, fmt.Sprintf("journal-%d.jsonl", os.Getpid()))
			if busy {
				lockFile, err := os.OpenFile(spoolPath, os.O_CREATE|os.O_RDWR, fileMode)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := errors.Join(unix.Flock(int(lockFile.Fd()), unix.LOCK_UN), lockFile.Close()); err != nil {
						t.Errorf("release spool fixture: %v", err)
					}
				})
				if err := unix.Flock(int(lockFile.Fd()), unix.LOCK_EX); err != nil {
					t.Fatal(err)
				}
			}

			// Force the open to consume the wait budget. An available lock still
			// permits one immediate attempt; a busy lock must fail without waiting.
			err := journal.appendSpoolWithOpenHook(context.Background(), []byte("{}\n"), func() {
				time.Sleep(2 * journal.opts.LockTimeout)
			})
			if busy && !errors.Is(err, ErrLockTimeout) {
				t.Fatalf("busy spool error = %v, want %v", err, ErrLockTimeout)
			}
			if !busy && err != nil {
				t.Fatalf("available spool error = %v", err)
			}
			data, readErr := os.ReadFile(spoolPath)
			if readErr != nil {
				t.Fatal(readErr)
			}
			want := "{}\n"
			if busy {
				want = ""
			}
			if string(data) != want {
				t.Fatalf("spool = %q, want %q", data, want)
			}
		})
	}
}

func TestAppendSpoolStopsRetryingPromotedFileAfterTimeout(t *testing.T) {
	t.Parallel()

	journal, paths := testJournal(t, JournalOptions{LockTimeout: time.Millisecond})
	spoolPath := filepath.Join(paths.SpoolDir, fmt.Sprintf("journal-%d.jsonl", os.Getpid()))
	promotedPath := filepath.Join(paths.JournalDir, "events-spool-slow-open.jsonl")
	err := journal.appendSpoolWithOpenHook(context.Background(), []byte("{}\n"), func() {
		if err := os.Rename(spoolPath, promotedPath); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * journal.opts.LockTimeout)
	})
	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("promoted spool error = %v, want %v", err, ErrLockTimeout)
	}
	if data, err := os.ReadFile(promotedPath); err != nil || len(data) != 0 {
		t.Fatalf("promoted spool changed: %q, err = %v", data, err)
	}
	if _, err := os.Stat(spoolPath); !os.IsNotExist(err) {
		t.Fatalf("writer retried after timeout: %v", err)
	}
}

func TestPromoteSpoolSkipsBusyActiveWriter(t *testing.T) {
	t.Parallel()

	journal, paths := testJournal(t, JournalOptions{})
	spoolPath := filepath.Join(paths.SpoolDir, "journal-4242.jsonl")
	record, err := json.Marshal(testEnvelope("spool.busy", "busy"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spoolPath, append(record, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	active, err := os.OpenFile(spoolPath, os.O_RDWR, fileMode)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(active.Fd()), unix.LOCK_EX); err != nil {
		_ = active.Close()
		t.Fatal(err)
	}

	report, err := journal.PromoteSpool(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.BusySpoolFiles != 1 || report.PromotedFiles != 0 {
		t.Fatalf("busy promotion = %+v", report)
	}
	if _, err := os.Stat(spoolPath); err != nil {
		t.Fatalf("busy spool was claimed: %v", err)
	}
	if err := errors.Join(unix.Flock(int(active.Fd()), unix.LOCK_UN), active.Close()); err != nil {
		t.Fatal(err)
	}

	report, err = journal.PromoteSpool(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.PromotedFiles != 1 || report.PromotedRecords != 1 {
		t.Fatalf("retry promotion = %+v", report)
	}
}

func TestSpoolPromotionIsAtomicForConcurrentSnapshots(t *testing.T) {
	t.Parallel()

	journal, paths := testJournal(t, JournalOptions{})
	spoolPath := filepath.Join(paths.SpoolDir, "journal-4242.jsonl")
	record, _ := json.Marshal(testEnvelope("spool.snapshot", "atomic"))
	if err := os.WriteFile(spoolPath, append(record, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(spoolPath)
	if err != nil {
		t.Fatal(err)
	}
	claimed := make(chan string, 1)
	release := make(chan struct{})
	promoted := make(chan error, 1)
	go func() {
		_, err := journal.promoteSpool(context.Background(), spoolPromotionHooks{afterClaim: func(path string) error {
			claimed <- path
			<-release
			return nil
		}})
		promoted <- err
	}()
	claimPath := <-claimed
	if _, err := os.Stat(claimPath); err != nil {
		t.Fatalf("claimed spool missing: %v", err)
	}
	during, err := journal.Snapshot(context.Background(), Selector{Stages: []string{"spool.snapshot"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(during.Records) != 1 || during.Statistics.SpoolFilesRead != 1 {
		t.Fatalf("snapshot during promotion = %+v", during)
	}
	close(release)
	if err := <-promoted; err != nil {
		t.Fatal(err)
	}
	segments, err := filepath.Glob(filepath.Join(paths.JournalDir, "events-spool-*.jsonl"))
	if err != nil || len(segments) != 1 {
		t.Fatalf("promoted segments = %v, err = %v", segments, err)
	}
	after, err := os.Stat(segments[0])
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Fatal("promotion copied the spool instead of atomically renaming its inode")
	}
	if after.Mode().Perm() != fileMode {
		t.Fatalf("promoted segment mode = %o, want %o", after.Mode().Perm(), fileMode)
	}
	delta, err := journal.Snapshot(context.Background(), Selector{Stages: []string{"spool.snapshot"}}, &during.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(delta.Records) != 0 {
		t.Fatalf("renamed inode replayed through snapshot cursor: %+v", delta.Records)
	}
}
