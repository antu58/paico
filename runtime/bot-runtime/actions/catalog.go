// Package actions embeds the same closed action contracts used by the MCP bridge.
package actions

import _ "embed"

//go:embed catalog.json
var Catalog []byte

//go:embed vocabulary.json
var Vocabulary []byte

//go:embed agents.txt
var Agents string
