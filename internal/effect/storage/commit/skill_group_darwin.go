//go:build darwin

package commit

import "golang.org/x/sys/unix"

func skillCreateGroup(parent *unix.Stat_t) uint32 { return parent.Gid }

// PlannedSkillChildGroup applies to ordinary-mode directories created by a skill plan.
func PlannedSkillChildGroup(parent string) string { return parent }

func selectedOpenedPath(fd int) (string, error) { return darwinOpenedPath(fd) }
