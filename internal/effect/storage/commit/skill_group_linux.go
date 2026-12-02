//go:build linux

package commit

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

func skillCreateGroup(parent *unix.Stat_t) uint32 {
	if parent.Mode&unix.S_ISGID != 0 {
		return parent.Gid
	}
	return uint32(os.Getegid())
}

// PlannedSkillChildGroup applies to ordinary-mode directories created by a skill plan.
func PlannedSkillChildGroup(parent string) string { return formatSkillGID(uint32(os.Getegid())) }

func selectedOpenedPath(fd int) (string, error) {
	return os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
}
