// Package lintrules has no code: its tests check the depguard rules of .golangci.yml against the imports of every
// Go file of the module, of every OS and build tag, and the closure of the dependencies of the two commands.
// They also read the release workflow .github/workflows/release.yml as lines (internal/yaml cannot read it) and check
// that its actions are pinned to commit SHAs, and its permissions and timeout-minutes.
package lintrules
