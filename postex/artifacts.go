package postex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const MaxArtifactBytes int64 = 32 << 20

// ArtifactStore keeps postex blobs outside PostgreSQL. Rows are metadata and
// the hash-addressed file is the evidence; a deleted row never deletes the
// audit trail of what ran.
type ArtifactStore struct {
	DB  *db.DB
	Dir string
}

func NewArtifactStore(store *db.DB, dir string) *ArtifactStore {
	return &ArtifactStore{DB: store, Dir: dir}
}

func (s *ArtifactStore) blobPath(hash string) (string, error) {
	if len(hash) != 64 {
		return "", errors.New("invalid artifact hash")
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return "", errors.New("invalid artifact hash")
	}
	return filepath.Join(s.Dir, "blobs", hash[:2], hash+".bin"), nil
}

func (s *ArtifactStore) Put(ctx context.Context, companyID, sessionID int64, kind, filename, contentType string, r io.Reader) (*db.PostexArtifact, error) {
	return s.put(ctx, companyID, sessionID, kind, filename, contentType, true, r)
}

// PutEvidence always creates a row, even when the same bytes already exist in
// the session. The blob remains content-addressed and shared, but each executed
// action keeps its own artifact row so evidence stays attached to that action.
func (s *ArtifactStore) PutEvidence(ctx context.Context, companyID, sessionID int64, kind, filename, contentType string, r io.Reader) (*db.PostexArtifact, error) {
	return s.put(ctx, companyID, sessionID, kind, filename, contentType, false, r)
}

func (s *ArtifactStore) put(ctx context.Context, companyID, sessionID int64, kind, filename, contentType string, reuseRow bool, r io.Reader) (*db.PostexArtifact, error) {
	if s == nil || s.DB == nil || strings.TrimSpace(s.Dir) == "" {
		return nil, errors.New("artifact store is not configured")
	}
	if companyID <= 0 || sessionID <= 0 {
		return nil, fmt.Errorf("%w: company and session are required", db.ErrPostexArtifactInvalid)
	}
	if kind == "" {
		kind = "other"
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	stage := filepath.Join(s.Dir, ".staging")
	if err := os.MkdirAll(stage, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(stage, "artifact-")
	if err != nil {
		return nil, err
	}
	defer func() { f.Close(); os.Remove(f.Name()) }()
	limited := io.LimitReader(r, MaxArtifactBytes+1)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), limited)
	if err != nil {
		return nil, err
	}
	if n > MaxArtifactBytes {
		return nil, fmt.Errorf("%w: artifact exceeds %d bytes", db.ErrPostexArtifactInvalid, MaxArtifactBytes)
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	hash := hex.EncodeToString(h.Sum(nil))
	if reuseRow {
		if existing, err := s.DB.FindPostexArtifactByHash(ctx, sessionID, hash); err != nil {
			return nil, err
		} else if existing != nil {
			return existing, nil
		}
	}
	path, err := s.blobPath(hash)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		if err := os.Rename(f.Name(), path); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	expires := time.Now().Add(30 * 24 * time.Hour)
	return s.DB.InsertPostexArtifact(ctx, db.PostexArtifactInput{
		CompanyID:   companyID,
		SessionID:   sessionID,
		Kind:        kind,
		Filename:    filename,
		ContentType: contentType,
		SizeBytes:   n,
		SHA256:      hash,
		StorageURI:  "local:" + hash,
		ExpiresAt:   &expires,
	})
}

func (s *ArtifactStore) Open(ctx context.Context, a *db.PostexArtifact) (io.ReadCloser, error) {
	if s == nil || a == nil || a.DeletedAt != nil {
		return nil, db.ErrPostexArtifactNotFound
	}
	hash := strings.TrimPrefix(a.StorageURI, "local:")
	path, err := s.blobPath(hash)
	if err != nil {
		return nil, err
	}
	return os.Open(path)
}

func (s *ArtifactStore) ReadAll(ctx context.Context, a *db.PostexArtifact) ([]byte, error) {
	f, err := s.Open(ctx, a)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, MaxArtifactBytes+1))
}

// Remove expires one artifact row and unlinks its blob only when no other live
// row references the same content hash. PostgreSQL remains the audit source.
func (s *ArtifactStore) Remove(ctx context.Context, a *db.PostexArtifact) error {
	if s == nil || s.DB == nil || a == nil {
		return db.ErrPostexArtifactNotFound
	}
	if a.DeletedAt != nil {
		return nil
	}
	// Mark the row first: a live row must never point at a blob that is already
	// gone. An interrupted unlink only leaves an orphan blob, which is
	// recoverable; the reverse order is not.
	if err := s.DB.DeletePostexArtifact(ctx, a.ID); err != nil {
		return err
	}
	refs, err := s.DB.CountLivePostexArtifactBlobRefs(ctx, a.StorageURI, a.ID)
	if err != nil {
		return err
	}
	if refs == 0 {
		hash := strings.TrimPrefix(a.StorageURI, "local:")
		if path, err := s.blobPath(hash); err == nil {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
