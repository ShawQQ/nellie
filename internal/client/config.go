package client

import "fmt"

type ClientProtocol uint8

const (
	ProtocolTCP ClientProtocol = iota //default
	ProtocolUTP
)

func (p ClientProtocol) String() string {
	switch p {
	case ProtocolTCP:
		return "tcp"
	case ProtocolUTP:
		return "utp"
	default:
		return fmt.Sprintf("unknown(%d)", uint8(p))
	}
}

type ClientConfig struct {
	DownloadDir string
	Protocol    ClientProtocol
}
