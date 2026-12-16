module github.com/OpenRAE/lilrae

// CI installs the release that the go directive names, and govulncheck
// checks the standard library of that release, so it names the patch release.
go 1.27.5

// Node.js trees hold third-party Go files. Package patterns such as ./...
// skip them.
ignore node_modules

require (
	github.com/OpenRAE/rae/implementations/go v0.0.0-20261216191028-5ba4492265c4
	github.com/compose-spec/compose-go/v2 v2.17.0
	github.com/google/go-cmp v0.7.0
	github.com/gowebpki/jcs v1.0.2
	github.com/sirupsen/logrus v1.10.1
	golang.org/x/crypto v0.59.0
	golang.org/x/mod v0.43.0
	golang.org/x/sys v0.50.0
)

require (
	github.com/autonubil/go-wazuh v1.4.0 // indirect
	github.com/goccy/go-yaml v1.19.2 // indirect
	github.com/klauspost/cpuid/v2 v2.2.4 // indirect
	github.com/knqyf263/go-rpm-version v0.0.0-20260811110310-1815e1f1b790 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	github.com/zeebo/blake3 v0.2.4 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/text v0.44.0 // indirect
)
