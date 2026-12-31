package userexec

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
)

type Owner struct {
	UID    int
	GID    int
	User   string
	Home   string
	Groups []uint32
}

func OwnerOf(path string) (Owner, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return Owner{}, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Owner{}, false
	}
	uid := int(stat.Uid)
	gid := int(stat.Gid)
	entry, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return Owner{}, false
	}
	if parsed, err := strconv.Atoi(entry.Gid); err == nil {
		gid = parsed
	}
	owner := Owner{
		UID:  uid,
		GID:  gid,
		User: entry.Username,
		Home: entry.HomeDir,
	}
	if groups, err := entry.GroupIds(); err == nil {
		for _, group := range groups {
			if value, err := strconv.Atoi(group); err == nil {
				owner.Groups = append(owner.Groups, uint32(value))
			}
		}
	}
	return owner, true
}

type Runner struct {
	Owner Owner
}

func (r Runner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	command.Env = ownerEnvironment(r.Owner, env)
	command.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{
			Uid:    uint32(r.Owner.UID),
			Gid:    uint32(r.Owner.GID),
			Groups: r.Owner.Groups,
		},
	}
	output, err := command.CombinedOutput()
	return strings.TrimSpace(string(output)), err
}

func ownerEnvironment(owner Owner, extra []string) []string {
	overrides := map[string]string{
		"HOME":    owner.Home,
		"USER":    owner.User,
		"LOGNAME": owner.User,
	}
	result := make([]string, 0, len(os.Environ())+len(overrides)+len(extra))
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if _, replaced := overrides[key]; replaced {
			continue
		}
		result = append(result, entry)
	}
	for key, value := range overrides {
		result = append(result, key+"="+value)
	}
	result = append(result, extra...)
	return result
}
