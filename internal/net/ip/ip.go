package ip

type IPFamily uint8

const (
	IPv4 IPFamily = iota + 1
	IPv6
)

func (p IPFamily) AddrSize() int {
	switch p {
	case IPv4:
		return 4
	case IPv6:
		return 16
	default:
		return 0
	}
}

func (p IPFamily) String() string {
	switch p {
	case IPv4:
		return "4"
	case IPv6:
		return "6"
	default:
		return ""
	}
}
