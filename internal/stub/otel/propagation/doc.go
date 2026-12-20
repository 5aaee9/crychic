// SPDX-License-Identifier: AGPL-3.0-or-later

// Empty package stub so "go mod tidy" can resolve the unreachable test-only
// chain psrpc/pkg/bus.test -> dockertest -> moby/client -> otelhttp.
// Intentionally empty so any real import fails to compile.
package propagation
