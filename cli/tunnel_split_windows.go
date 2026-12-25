package main

import "context"

const networkArg = "--network-half"

// On Windows the tunnel is one process, a Windows service.
func runConfined(context.Context, network, func(string, ...any)) bool { return false }

func networkCmd() int { return 2 }
