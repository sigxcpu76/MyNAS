package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/sigxcpu/nas/internal/domain"
	"github.com/sigxcpu/nas/internal/ports"
)

// TarGzCodec implements ports.BackupCodec using plain .tar.gz archives with manifest.json SHA-256 verification.
type TarGzCodec struct{}

var _ ports.BackupCodec = (*TarGzCodec)(nil)

func NewTarGzCodec() *TarGzCodec { return &TarGzCodec{} }

func (TarGzCodec) Encode(manifest domain.BackupManifest, entries []domain.BackupEntry) ([]byte, domain.BackupManifest, error) {
	return EncodeBundle(manifest, entries)
}

func (TarGzCodec) Decode(raw []byte) (*domain.BackupManifest, []domain.BackupEntry, error) {
	return DecodeBundle(raw)
}

const (
	manifestFileName = "manifest.json"
	maxEntrySize     = 16 * 1024 * 1024 // 16 MiB per descriptor file
)

// EncodeBundle packages manifest.json and all BackupEntries into a deterministic .tar.gz archive.
func EncodeBundle(manifest domain.BackupManifest, entries []domain.BackupEntry) ([]byte, domain.BackupManifest, error) {
	if manifest.SchemaVersion == 0 {
		manifest.SchemaVersion = domain.BackupSchemaVersion
	}
	if manifest.CreatedAt.IsZero() {
		manifest.CreatedAt = time.Now().UTC()
	}
	manifest.Checksums = make(map[string]string, len(entries))

	// Sort entries deterministically by section/path.
	sorted := make([]domain.BackupEntry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Section != sorted[j].Section {
			return sorted[i].Section < sorted[j].Section
		}
		return sorted[i].Path < sorted[j].Path
	})

	sectionSet := make(map[string]struct{})
	for _, e := range sorted {
		rel, err := archivePath(e.Section, e.Path)
		if err != nil {
			return nil, manifest, err
		}
		sum := sha256.Sum256(e.Data)
		manifest.Checksums[rel] = hex.EncodeToString(sum[:])
		sectionSet[e.Section] = struct{}{}
	}
	if len(manifest.Sections) == 0 {
		for sec := range sectionSet {
			manifest.Sections = append(manifest.Sections, sec)
		}
		sort.Strings(manifest.Sections)
	}

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, manifest, fmt.Errorf("marshal manifest: %w", err)
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	if err := writeTarFile(tw, manifestFileName, manifestBytes, 0o600, manifest.CreatedAt); err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return nil, manifest, err
	}

	for _, e := range sorted {
		rel, err := archivePath(e.Section, e.Path)
		if err != nil {
			_ = tw.Close()
			_ = gz.Close()
			return nil, manifest, err
		}
		mode := int64(e.Mode)
		if mode == 0 {
			mode = 0o600
		}
		if err := writeTarFile(tw, rel, e.Data, mode, manifest.CreatedAt); err != nil {
			_ = tw.Close()
			_ = gz.Close()
			return nil, manifest, err
		}
	}

	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return nil, manifest, fmt.Errorf("close tar writer: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, manifest, fmt.Errorf("close gzip writer: %w", err)
	}
	return buf.Bytes(), manifest, nil
}

// DecodeBundle unpacks a .tar.gz bundle, validates manifest.json, rejects path traversal,
// and verifies SHA-256 checksums for every entry.
func DecodeBundle(raw []byte) (*domain.BackupManifest, []domain.BackupEntry, error) {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: invalid gzip archive: %v", domain.ErrInvalidArgument, err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var manifest *domain.BackupManifest
	files := make(map[string]domain.BackupEntry)

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("%w: corrupted tar archive: %v", domain.ErrInvalidArgument, err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if hdr.Size < 0 || hdr.Size > maxEntrySize {
			return nil, nil, fmt.Errorf("%w: entry %q exceeds max size (%d bytes)", domain.ErrInvalidArgument, hdr.Name, maxEntrySize)
		}

		clean, err := sanitizeArchiveName(hdr.Name)
		if err != nil {
			return nil, nil, err
		}

		data, err := io.ReadAll(io.LimitReader(tr, maxEntrySize+1))
		if err != nil {
			return nil, nil, fmt.Errorf("read entry %q: %w", clean, err)
		}
		if int64(len(data)) > maxEntrySize {
			return nil, nil, fmt.Errorf("%w: entry %q exceeds max size", domain.ErrInvalidArgument, clean)
		}

		if clean == manifestFileName {
			var m domain.BackupManifest
			if err := json.Unmarshal(data, &m); err != nil {
				return nil, nil, fmt.Errorf("%w: invalid manifest.json: %v", domain.ErrInvalidArgument, err)
			}
			manifest = &m
			continue
		}

		section, relPath, ok := strings.Cut(clean, "/")
		if !ok || section == "" || relPath == "" {
			return nil, nil, fmt.Errorf("%w: unexpected archive path %q", domain.ErrInvalidArgument, clean)
		}

		files[clean] = domain.BackupEntry{
			Section: section,
			Path:    relPath,
			Data:    data,
			Mode:    uint32(hdr.Mode & 0o777),
		}
	}

	if manifest == nil {
		return nil, nil, fmt.Errorf("%w: bundle missing manifest.json", domain.ErrInvalidArgument)
	}
	if manifest.SchemaVersion != domain.BackupSchemaVersion {
		return nil, nil, fmt.Errorf("%w: unsupported backup schema version %d", domain.ErrInvalidArgument, manifest.SchemaVersion)
	}

	// Verify checksums for every file listed in manifest and reject unlisted files.
	for rel, expected := range manifest.Checksums {
		entry, ok := files[rel]
		if !ok {
			return nil, nil, fmt.Errorf("%w: bundle missing expected file %q", domain.ErrInvalidArgument, rel)
		}
		sum := sha256.Sum256(entry.Data)
		actual := hex.EncodeToString(sum[:])
		if actual != expected {
			return nil, nil, fmt.Errorf("%w: checksum mismatch for %q", domain.ErrInvalidArgument, rel)
		}
	}
	if len(files) != len(manifest.Checksums) {
		return nil, nil, fmt.Errorf("%w: bundle contains files not listed in manifest.json", domain.ErrInvalidArgument)
	}

	entries := make([]domain.BackupEntry, 0, len(files))
	for _, entry := range files {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Section != entries[j].Section {
			return entries[i].Section < entries[j].Section
		}
		return entries[i].Path < entries[j].Path
	})

	return manifest, entries, nil
}

func writeTarFile(tw *tar.Writer, name string, data []byte, mode int64, modTime time.Time) error {
	hdr := &tar.Header{
		Name:    name,
		Mode:    mode,
		Size:    int64(len(data)),
		ModTime: modTime,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("write tar header %q: %w", name, err)
	}
	if _, err := tw.Write(data); err != nil {
		return fmt.Errorf("write tar body %q: %w", name, err)
	}
	return nil
}

func archivePath(section, relPath string) (string, error) {
	if section == "" || strings.Contains(section, "/") || strings.Contains(section, "..") {
		return "", fmt.Errorf("%w: invalid backup section %q", domain.ErrInvalidArgument, section)
	}
	clean, err := sanitizeArchiveName(path.Join(section, relPath))
	if err != nil {
		return "", err
	}
	return clean, nil
}

func sanitizeArchiveName(name string) (string, error) {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return "", fmt.Errorf("%w: unsafe archive path %q", domain.ErrInvalidArgument, name)
	}
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("%w: unsafe archive path %q", domain.ErrInvalidArgument, name)
	}
	return clean, nil
}
