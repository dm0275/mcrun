package common

import "github.com/dm0275/mcrun/pkg/mods/curseforge"

// Keep old scripts from silently starting a server without the requested mods.
type deferredCurseForgeFlag struct{}

func (deferredCurseForgeFlag) String() string { return "" }
func (deferredCurseForgeFlag) Type() string   { return "string" }
func (deferredCurseForgeFlag) Set(string) error {
	return curseforge.ErrDeferred
}
