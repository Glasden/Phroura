//go:build !windows

package main

// SetIconLit does nothing: the lit icon is a resource of the Windows
// executable, the app's only target (DESIGN §9.18).
func (p *platform) SetIconLit(bool) {}
