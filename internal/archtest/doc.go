// Package archtest holds tests that check the shape of the codebase
// rather than its behavior. It has no code of its own.
//
// The rules it enforces:
//
//   - core packages (internal/core/...) import neither adapters, nor
//     the CLI, nor the service; they may use support packages
//     (exitcode, version, …) and each other.
//   - core packages do no I/O of their own: no net, os, os/exec or
//     syscall. They get data through interfaces adapters implement.
//   - adapter packages (internal/adapters/...) import neither the CLI
//     nor the service.
//   - support packages (the rest of internal/) import only other
//     support packages.
//   - internal/cli, internal/service and cmd/... wire the program
//     together and may import anything.
package archtest
