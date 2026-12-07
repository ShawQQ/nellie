package tracker

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"net/url"
	"strconv"
	"time"

	ip "github.com/ShawQQ/nellie/internal/net"
)

const (
	udpProtocolID uint64 = 0x41727101980 // costante magica della richiesta di connect

	udpActionConnect  uint32 = 0
	udpActionAnnounce uint32 = 1
	udpActionError    uint32 = 3

	udpConnectRequestSize  = 16
	udpConnectResponseSize = 16
	udpAnnounceRequestSize = 98
	udpAnnounceHeaderSize  = 20 // action, transaction id, interval, leechers, seeders
	udpErrorHeaderSize     = 8  // action, transaction id (poi il messaggio)

	maxUDPPacketSize = 1<<16 - 1

	udpConnectionTTL = time.Minute // un connection id vale un minuto dopo la ricezione

	// BEP 15: dopo n ritrasmissioni senza risposta si aspetta 15 * 2^n secondi, con n <= 8
	defaultUDPTimeout = 15 * time.Second
	defaultUDPRetries = 3
	maxUDPRetries     = 8
)

type UDPTracker struct {
	AnnounceURL *url.URL
	Timeout     time.Duration
	Retries     int
	key         uint32
}

type udpConnectResponse struct {
	Action        uint32
	TranscationID uint32
	ConnectionID  uint64
}

type udpAnnounceResponse struct {
	Action        uint32
	TransactionID uint32
	Interval      int32
	Leechers      int32
	Seeders       int32
	Peers         []byte
}

type udpErrorResponse struct {
	Action        uint32
	TransactionID uint32
	Message       string
}
type udpRequest struct {
	Action uint32
	tid    uint32
	packet []byte
}

type udpSocket struct {
	conn   *net.UDPConn
	family ip.IPFamily
}

func (socket *udpSocket) close() {
	socket.conn.Close()
}

func NewUDPTracker(announce string, timeout time.Duration, retries int) (Tracker, error) {
	u, err := validUDPAnnounce(announce)
	if err != nil {
		return nil, err
	}
	return &UDPTracker{AnnounceURL: u, Timeout: timeout, Retries: retries, key: genUDPKey()}, nil
}

func (t *UDPTracker) Announce(ctx context.Context, req *TrackerRequest) (*AnnounceResponse, error) {
	if req == nil {
		return nil, fmt.Errorf("nil request")
	}
	err := req.Validate()
	if err != nil {
		return nil, err
	}
	err = validUDPSize(req)
	if err != nil {
		return nil, err
	}
	socket, err := t.openSocket()
	if err != nil {
		return nil, err
	}
	defer socket.close()
	stop := context.AfterFunc(ctx, func() { socket.close() })
	defer stop()

	return t.exchange(ctx, *socket, req)
}

func (t *UDPTracker) openSocket() (*udpSocket, error) {
	addr, err := net.ResolveUDPAddr("udp", t.AnnounceURL.Host)
	if err != nil {
		return nil, &TrackerError{Msg: fmt.Sprintf("can't resolve tracker host, got: %s, err: %s", t.AnnounceURL.Host, err)}
	}
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		return nil, &TrackerError{Msg: fmt.Sprintf("can't open UDP socket to %s, got: %s", addr, err)}
	}
	family := ip.IPv6
	if addr.IP.To4() != nil {
		family = ip.IPv4
	}
	socket := &udpSocket{
		conn:   conn,
		family: family,
	}
	return socket, nil
}

func (t *UDPTracker) exchange(ctx context.Context, socket udpSocket, req *TrackerRequest) (*AnnounceResponse, error) {
	buf := make([]byte, maxUDPPacketSize)

	return nil, nil
}

func validUDPAnnounce(announce string) (*url.URL, error) {
	u, err := url.Parse(announce)
	if err != nil {
		return nil, &TrackerError{Msg: fmt.Sprintf("invalid announce url for udp, got: %s", announce)}
	}
	if u.Scheme != "udp" {
		return nil, &TrackerError{Msg: fmt.Sprintf("invalid announce url for udp, got: %s", announce)}
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if u.Hostname() == "" || err != nil || port == 0 {
		return nil, &TrackerError{Msg: fmt.Sprintf("invalid announce url for udp, got: %s", announce)}
	}
	return u, nil
}

func validUDPSize(req *TrackerRequest) error {
	if req.Uploaded > math.MaxInt64 {
		return &TrackerError{Msg: "uploaded can't fit in UDP tracker"}
	}
	if req.Downloaded > math.MaxInt64 {
		return &TrackerError{Msg: "downloaded can't fit in UDP tracker"}
	}
	if req.Left > math.MaxInt64 {
		return &TrackerError{Msg: "left can't fit in UDP tracker"}
	}
	return nil
}

func convertRequestEventToUDP(e TrackerEvent) int {
	switch e {
	case EventCompleted:
		return 1
	case EventStarted:
		return 2
	case EventStopped:
		return 3
	default:
		return 0
	}
}

func genUDPKey() uint32 {
	var b [4]byte
	rand.Read(b[:])
	return binary.BigEndian.Uint32(b[:])
}
