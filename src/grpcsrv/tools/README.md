# Build tools

A module of its own, holding nothing but the `buf` code generator used by `make proto`.
This keeps the root `go.mod` lean.

The protoc plugins (`protoc-gen-go`, `protoc-gen-go-grpc`) are tool dependencies of `src/go.mod`.
`buf.gen.yaml` invokes them with `go tool`.
