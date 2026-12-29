package main

import "github.com/antu58/paico/packages/protocol"

func (a *app) safeMemoryContent(s string) bool {
	return protocol.SafeEvidence(s) && a.runtimeLiteralsText(s) == s
}
