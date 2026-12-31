package service

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/ojuny-project/nix-connect/internal/deploy"
	"github.com/ojuny-project/nix-connect/internal/userexec"
)

func (s *Service) gitRunner(path string) deploy.Runner {
	if path == "" || os.Geteuid() != 0 {
		return s.runner()
	}
	owner, ok := userexec.OwnerOf(path)
	if !ok || owner.UID == 0 {
		return s.runner()
	}
	return userexec.Runner{Owner: owner}
}

func (s *Service) RepairLocalCheckoutOwnership() {
	if s == nil || s.Store == nil || !s.Store.Registration.Registered() {
		return
	}
	path := s.localFlakePath(s.Store.Registration)
	if path == "" {
		return
	}
	_ = s.repairGitOwnership(path)
}

func (s *Service) repairGitOwnership(path string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	owner, ok := userexec.OwnerOf(path)
	if !ok || owner.UID == 0 {
		return nil
	}
	return filepath.WalkDir(path, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return nil
		}
		if int(stat.Uid) != 0 {
			return nil
		}
		return os.Lchown(current, owner.UID, owner.GID)
	})
}
