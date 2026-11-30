//go:build !android

package transport

import "net"

func systemInterfaces() ([]net.Interface, error) {
	return net.Interfaces()
}
