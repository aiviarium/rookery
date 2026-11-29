// The end-to-end test of `rookery server install`, in its own module: it
// drives Zitadel's login pages with chromedp. It follows the rookery
// module's Go version (1.27.3, which Nebula v1.12 needs). Run it with
// `make e2e` (GOWORK=off).
module github.com/aiviarium/rookery/rookery/e2e

go 1.27.3

require (
	github.com/aiviarium/rookery/rookery v0.0.0
	github.com/chromedp/chromedp v0.24.0
)

require (
	filippo.io/bigmod v0.1.0 // indirect
	github.com/aiviarium/rookery/interfaces v0.0.0 // indirect
	github.com/aiviarium/rookery/platform v0.0.0 // indirect
	github.com/aiviarium/sparrow/go v0.0.0-20261129004916-ea01e96866d8 // indirect
	github.com/chromedp/cdproto v0.160.1 // indirect
	github.com/coder/websocket v1.8.14 // indirect
	github.com/dunglas/httpsfv v1.1.0 // indirect
	github.com/go-json-experiment/json v0.0.0-20260213210345-44df1a37e875 // indirect
	github.com/quic-go/qpack v0.6.0 // indirect
	github.com/quic-go/quic-go v0.59.0 // indirect
	github.com/quic-go/webtransport-go v0.10.0 // indirect
	github.com/slackhq/nebula v1.12.0 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/crypto v0.58.0 // indirect
	golang.org/x/net v0.61.0 // indirect
	golang.org/x/sys v0.49.0 // indirect
	golang.org/x/text v0.43.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)

replace (
	github.com/aiviarium/rookery/interfaces => ../../interfaces
	github.com/aiviarium/rookery/platform => ../../platform
	github.com/aiviarium/rookery/rookery => ..
	// Goes once Sparrow's rookery-prereqs branch is merged and pushed.
	github.com/aiviarium/sparrow/go => ../../../sparrow/go
)
