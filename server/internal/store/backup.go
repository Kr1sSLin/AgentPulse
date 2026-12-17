package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentpulse/server/internal/model"
)

// CreateBackup executes an online hot backup via SQLite VACUUM INTO inside <data_dir>/backups/.
func (s *Store) CreateBackup(ctx context.Context) (*model.BackupInfo, error) {
	backupsDir := filepath.Join(s.dataDir, "backups")
	if err := os.MkdirAll(backupsDir, 0o755); err != nil {
		return nil, fmt.Errorf("mkdir backups dir: %w", err)
	}

	now := time.Now().UTC()
	shortID := s.NewULID()
	if len(shortID) > 10 {
		shortID = shortID[len(shortID)-10:]
	}
	filename := fmt.Sprintf("agentpulse-%s-%s.db", now.Format("20060102-150405"), shortID)
	destPath := filepath.Join(backupsDir, filename)

	// SQLite VACUUM INTO takes a string literal path; convert to forward slashes and escape single quotes.
	sqlPath := strings.ReplaceAll(filepath.ToSlash(destPath), "'", "''")
	stmt := fmt.Sprintf("VACUUM INTO '%s'", sqlPath)
	if _, err := s.db.ExecContext(ctx, stmt); err != nil {
		_ = os.Remove(destPath)
		return nil, fmt.Errorf("sqlite vacuum into: %w", err)
	}

	fi, err := os.Stat(destPath)
	if err != nil {
		return nil, fmt.Errorf("stat backup file: %w", err)
	}

	return &model.BackupInfo{
		BackupFile: filename,
		Path:       filepath.ToSlash(destPath),
		SizeBytes:  fi.Size(),
		CreatedAt:  now.Format(time.RFC3339),
	}, nil
}
