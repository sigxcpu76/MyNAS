package domain

import (
	"fmt"
	"path/filepath"
	"strings"
)

type CifsShare struct {
	ID                 string
	ShareName          string
	Path               string
	Comment            string
	ReadOnly           bool
	GuestOk            bool
	Browseable         bool
	ValidUsers         []string
	ValidGroups        []string
	CreateMask         string
	DirectoryMask      string
	Enabled            bool
	ReadList           []string
	WriteList          []string
	ForceUser          string
	ForceGroup         string
	GuestAccount       string
	GuestOnly          bool
	ForceCreateMode    string
	ForceDirectoryMode string
	ShadowCopy         bool
	RecycleBin         bool
}

type CifsGlobalConfig struct {
	Workgroup      string
	ServerString   string
	Security       string
	MapToGuest     string
	GuestAccount   string
	MaxLogSize     int32
	DisableSpoolss bool
	FruitAAPL      bool
	WSDDEnabled    bool
}

func DefaultCifsGlobalConfig() CifsGlobalConfig {
	return CifsGlobalConfig{
		Workgroup:      "WORKGROUP",
		ServerString:   "NAS Samba Server",
		Security:       "user",
		MapToGuest:     "Bad User",
		GuestAccount:   "nobody",
		MaxLogSize:     50,
		DisableSpoolss: true,
		FruitAAPL:      true,
		WSDDEnabled:    true,
	}
}

func validateShareFilesystemPath(rawPath string) (string, error) {
	if strings.ContainsRune(rawPath, '\x00') || !strings.HasPrefix(rawPath, "/") {
		return "", fmt.Errorf("%w: path %q must be an absolute filesystem path", ErrInvalidArgument, rawPath)
	}
	for _, seg := range strings.Split(rawPath, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: path %q must not contain parent directory traversal", ErrInvalidArgument, rawPath)
		}
	}
	cleaned := filepath.Clean(rawPath)
	if cleaned == "/" {
		return "", fmt.Errorf("%w: path %q cannot share the root filesystem", ErrInvalidArgument, rawPath)
	}
	return cleaned, nil
}

func (s *CifsShare) Validate() error {
	if err := ValidateResourceID(s.ID, "cifs_share_id"); err != nil {
		return err
	}
	cleanedPath, err := validateShareFilesystemPath(s.Path)
	if err != nil {
		return err
	}
	s.Path = cleanedPath
	if s.CreateMask == "" {
		s.CreateMask = "0664"
	}
	if s.DirectoryMask == "" {
		s.DirectoryMask = "0775"
	}
	if s.ForceCreateMode == "" {
		s.ForceCreateMode = "0664"
	}
	if s.ForceDirectoryMode == "" {
		s.ForceDirectoryMode = "0775"
	}
	return nil
}

type WebdavShare struct {
	ID            string
	ShareName     string
	Path          string
	URLPrefix     string
	Description   string
	ReadOnly      bool
	AllowedUsers  []string
	AllowedGroups []string
	Enabled       bool
}

func (s *WebdavShare) Validate() error {
	if err := ValidateResourceID(s.ID, "webdav_share_id"); err != nil {
		return err
	}
	if strings.EqualFold(s.ID, "dav") {
		return fmt.Errorf("%w: webdav_share_id %q is reserved", ErrInvalidArgument, s.ID)
	}
	cleanedPath, err := validateShareFilesystemPath(s.Path)
	if err != nil {
		return err
	}
	s.Path = cleanedPath
	s.URLPrefix = "/dav/" + s.ID
	return nil
}
