//go:build !windows && !linux && !darwin

package tray

func run(Menu) bool              { return false }
func stop()                      {}
func alert(string, string)       {}
func setTooltip(string)          {}
func notify(string, string) bool { return false }
