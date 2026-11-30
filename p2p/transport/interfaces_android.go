//go:build android

package transport

import (
	"net"

	"github.com/wlynxg/anet"
)

func systemInterfaces() ([]net.Interface, error) {
	return anet.Interfaces()
}
