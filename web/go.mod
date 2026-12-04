// This file is not for Go code. It marks web/ as a separate module so that
// `go vet ./...` and `go test ./...` at the repository root stop here and
// never descend into web/node_modules, where some npm packages ship .go
// files (LEARNINGS 2026-12-04, "node_modules is inside ./...").
module github.com/mxnuchim/relaymq/web

go 1.24
