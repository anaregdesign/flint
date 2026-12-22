module github.com/anaregdesign/flint/worker

go 1.26.11

require (
	connectrpc.com/connect v1.21.1
	github.com/anaregdesign/flint/core v0.13.0
	github.com/anaregdesign/whistle/pb v0.6.0
	github.com/anaregdesign/whistle/sdks/go v0.9.0
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/anaregdesign/flashlight/pb v0.11.0 // indirect
	github.com/anaregdesign/flashlight/sdks/go v0.15.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	google.golang.org/genproto v0.0.0-20260319201613-d00831a3d3e7 // indirect
)

replace github.com/anaregdesign/flint/core => ../core
