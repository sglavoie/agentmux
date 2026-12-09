package diagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func (s *CaptureStore) withLock(ctx context.Context, fn func() error) error {
	if err := ensurePrivateDirectory(s.paths.CaptureDir); err != nil {
		return err
	}
	lockContext := ctx
	if lockContext == nil {
		lockContext = context.Background()
	}
	if _, hasDeadline := lockContext.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		lockContext, cancel = context.WithTimeout(lockContext, s.lockWait)
		defer cancel()
	}
	lock, err := acquireFileLock(lockContext, s.lock, s.lockWait)
	if err != nil {
		return err
	}
	defer releaseFileLock(lock)
	return fn()
}

func (s *CaptureStore) maintainLocked() (CaptureStatus, error) {
	var status CaptureStatus
	descriptor, err := s.loadLocked(true)
	if err != nil {
		return status, err
	}
	now := s.now().UTC()
	descriptorChanged := false
	if descriptor != nil && descriptor.Active() && !now.Before(descriptor.ExpiresAt) {
		descriptor.Status = "expired"
		descriptor.EndedAt = &now
		descriptorChanged = true
	}
	cutoff := now.Add(-CapturePayloadKeep)
	entries, err := os.ReadDir(s.paths.CaptureDir)
	if err != nil {
		return status, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if !entry.IsDir() || !validLaunchID(entry.Name()) {
			continue
		}
		dir := filepath.Join(s.paths.CaptureDir, entry.Name())
		files, readErr := os.ReadDir(dir)
		if readErr != nil {
			continue
		}
		for _, file := range files {
			path := filepath.Join(dir, file.Name())
			info, infoErr := os.Lstat(path)
			if infoErr != nil || !info.Mode().IsRegular() || info.ModTime().After(cutoff) {
				continue
			}
			if removeErr := os.Remove(path); removeErr == nil {
				status.PurgedPayloads++
				status.PurgedBytes += info.Size()
			}
		}
		remaining, _ := os.ReadDir(dir)
		if descriptor != nil && descriptor.ID == entry.Name() {
			var bytes int64
			var payloads int
			for _, file := range remaining {
				info, infoErr := file.Info()
				if infoErr == nil && info.Mode().IsRegular() && strings.HasSuffix(file.Name(), ".raw.json") {
					bytes += info.Size()
					payloads++
				}
			}
			if descriptor.CapturedBytes != bytes || descriptor.CapturedPayloads != payloads {
				descriptor.CapturedBytes = bytes
				descriptor.CapturedPayloads = payloads
				descriptorChanged = true
			}
		}
		if len(remaining) == 0 {
			_ = os.Remove(dir)
		}
	}
	if descriptor != nil && descriptor.Active() && descriptor.QuotaBytes > 0 && descriptor.CapturedBytes >= descriptor.QuotaBytes {
		descriptor.Status = "quota_reached"
		descriptor.EndedAt = &now
		descriptorChanged = true
	}
	if descriptor != nil && descriptorChanged {
		if err := s.writeLocked(*descriptor); err != nil {
			return status, err
		}
	}
	status.Descriptor = descriptor
	return status, nil
}

func (s *CaptureStore) loadLocked(quarantine bool) (*CaptureDescriptor, error) {
	if err := validateRegularTarget(s.descriptor); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(s.descriptor)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var descriptor CaptureDescriptor
	if err := json.Unmarshal(data, &descriptor); err != nil || !validCaptureDescriptor(descriptor) {
		if quarantine {
			stamp := s.now().UTC().Format("20060102T150405.000000000Z")
			quarantined := s.descriptor + ".corrupt-" + stamp
			if renameErr := os.Rename(s.descriptor, quarantined); renameErr != nil {
				return nil, fmt.Errorf("diagnostics: invalid capture descriptor and quarantine failed: %w", renameErr)
			}
			return nil, nil
		}
		if err == nil {
			err = errors.New("invalid descriptor fields")
		}
		return nil, fmt.Errorf("diagnostics: decoding capture descriptor: %w", err)
	}
	return &descriptor, nil
}

func validCaptureDescriptor(descriptor CaptureDescriptor) bool {
	if descriptor.SchemaVersion != CaptureSchemaVersion || !validLaunchID(descriptor.ID) || descriptor.Scope.WindowID < 0 ||
		!descriptor.Scope.named() || !descriptor.IncludeHookPayloads ||
		descriptor.StartedAt.IsZero() || descriptor.ExpiresAt.Before(descriptor.StartedAt) ||
		descriptor.ExpiresAt.Sub(descriptor.StartedAt) > CaptureMaximumTTL || descriptor.QuotaBytes <= 0 ||
		descriptor.QuotaBytes > CaptureMaximumBytes || descriptor.CapturedBytes < 0 || descriptor.CapturedPayloads < 0 {
		return false
	}
	switch descriptor.Status {
	case "active", "stopped", "expired", "quota_reached":
		return true
	default:
		return false
	}
}

func (s *CaptureStore) writeLocked(descriptor CaptureDescriptor) error {
	data, err := json.MarshalIndent(descriptor, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := validateRegularTarget(s.descriptor); err != nil {
		return err
	}
	return atomicWritePrivate(s.descriptor, data)
}

func (s *CaptureStore) captureDirectory(id string) string {
	return filepath.Join(s.paths.CaptureDir, id)
}
