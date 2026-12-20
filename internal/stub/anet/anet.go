// SPDX-License-Identifier: AGPL-3.0-or-later

// Package anet is a stand-in for github.com/wlynxg/anet that uses the
// standard library's network interface functions.
//
// anet's net.zoneCache linkname is incompatible with the Go toolchain used by
// nsgo's Android builds, and crychic only uses these interface helpers.
package anet

import "net"

// Interfaces returns the system's network interfaces.
func Interfaces() ([]net.Interface, error) {
	return net.Interfaces()
}

// InterfaceAddrs returns the system's unicast interface addresses.
func InterfaceAddrs() ([]net.Addr, error) {
	return net.InterfaceAddrs()
}

// InterfaceAddrsByInterface returns the unicast addresses for ifi.
func InterfaceAddrsByInterface(ifi *net.Interface) ([]net.Addr, error) {
	return ifi.Addrs()
}

func SetAndroidVersion(uint) {}
