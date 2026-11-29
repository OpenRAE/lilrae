module github.com/OpenRAE/lilrae

// CI installs the release that the go directive names, and govulncheck
// checks the standard library of that release, so it names the patch release.
go 1.27.4

// Node.js trees hold third-party Go files. Package patterns such as ./...
// skip them.
ignore node_modules

require (
	github.com/ebitengine/purego v0.11.3
	github.com/google/go-cmp v0.7.0
	github.com/gowebpki/jcs v1.0.2
	golang.org/x/sys v0.50.0
)
