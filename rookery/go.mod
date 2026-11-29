module github.com/aiviarium/rookery/rookery

go 1.24.0

require (
	github.com/aiviarium/rookery/interfaces v0.0.0
	github.com/aiviarium/rookery/platform v0.0.0
	github.com/aiviarium/sparrow/go v0.0.0-20261129004916-ea01e96866d8
)

require (
	github.com/coder/websocket v1.8.14 // indirect
	github.com/dunglas/httpsfv v1.1.0 // indirect
	github.com/quic-go/qpack v0.6.0 // indirect
	github.com/quic-go/quic-go v0.59.0 // indirect
	github.com/quic-go/webtransport-go v0.10.0 // indirect
	golang.org/x/crypto v0.41.0 // indirect
	golang.org/x/net v0.43.0 // indirect
	golang.org/x/sys v0.35.0 // indirect
	golang.org/x/text v0.29.0 // indirect
)

replace (
	github.com/aiviarium/rookery/interfaces => ../interfaces
	github.com/aiviarium/rookery/platform => ../platform
)
