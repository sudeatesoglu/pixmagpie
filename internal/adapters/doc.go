// Package adapters is the root of the packages that talk to the outside
// world: the Pixoo (new and old device API), the Divoom cloud, the file
// system, the OS keychain, hotkeys and notifications.
//
// Each adapter implements an interface defined in internal/core. Adapters
// may import core packages, never the CLI.
package adapters
