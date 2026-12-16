//go:build !windows

// Package window shows the app in a window of its own.
package window

import "errors"

const Supported = false

type Window struct{}

func Open(Options) (*Window, error) { return nil, errors.New("no window on this system") }
func (*Window) Run()                {}
func (*Window) Show()               {}
func Tell(text string)              {}
func AllowOthers()                  {}
func Start(url string)              {}
func File(file string)              {}
