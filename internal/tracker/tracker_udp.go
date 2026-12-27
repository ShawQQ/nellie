package tracker

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/ShawQQ/nellie/internal/bencode"
	"github.com/ShawQQ/nellie/internal/net/ip"
	"github.com/ShawQQ/nellie/internal/peer"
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
	maxUDPRetries     = 8
)

type UDPTracker struct {
	AnnounceURL *url.URL
	Timeout     time.Duration
	Retries     int
	Key         uint32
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

type udpRequest struct {
	Action uint32
	Id     uint32
	Packet []byte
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
	if timeout <= 0 {
		timeout = defaultUDPTimeout
	}
	if retries < 0 || retries > maxUDPRetries {
		retries = maxUDPRetries
	}
	return &UDPTracker{AnnounceURL: u, Timeout: timeout, Retries: retries, Key: genUDPKey()}, nil
}

func NewUDPTrackerFromURL(announce string) (Tracker, error) {
	return NewUDPTracker(announce, defaultUDPTimeout, maxUDPRetries)
}

func (t *UDPTracker) Announce(ctx context.Context, req *TrackerRequest) (*AnnounceResponse, error) {
	if req == nil {
		slog.Error("Received a nil request in UDPTracker")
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
	stop := context.AfterFunc(ctx, func() {
		slog.InfoContext(ctx, "Closed UDP connection")
		socket.close()
	})
	defer stop()

	resp, err := t.exchange(socket, req)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return resp, err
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

func (t *UDPTracker) exchange(socket *udpSocket, req *TrackerRequest) (*AnnounceResponse, error) {
	buf := make([]byte, maxUDPPacketSize)
	cur := newUDPConnectRequest()
	timeouts := 0
	retries := t.Retries
	var connectedAt time.Time
	for {
		if cur.Action == udpActionAnnounce && time.Since(connectedAt) >= udpConnectionTTL { //connesione scaduta
			cur = newUDPConnectRequest()
		}
		_, err := socket.conn.Write(cur.Packet)
		if err != nil {
			return nil, err
		}
		packet, timedOut, err := t.waitResponse(socket, buf, cur.Id, t.Timeout<<timeouts)
		if err != nil {
			return nil, err
		}
		if timedOut {
			timeouts++
			if timeouts > retries {
				return nil, &TrackerError{Msg: fmt.Sprintf("tracker did not respond after %d tries", timeouts)}
			}
			continue
		}

		if cur.Action == udpActionConnect {
			connect, err := decodeUDPConnectResponse(packet)
			if err != nil {
				return nil, err
			}
			connectedAt = time.Now()
			cur = newUDPAnnounceRequest(connect.ConnectionID, t.Key, req)
			continue
		}
		return decodeUDPAnnounceResponse(packet, socket.family)
	}
}

func (t *UDPTracker) waitResponse(socket *udpSocket, buf []byte, trackerId uint32, wait time.Duration) ([]byte, bool, error) {
	err := socket.conn.SetReadDeadline(time.Now().Add(wait))
	if err != nil {
		return nil, false, err
	}
	for {
		n, err := socket.conn.Read(buf)
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) { //timeeout
				return nil, true, nil
			}
			return nil, false, err
		}
		if n < udpErrorHeaderSize || binary.BigEndian.Uint32(buf[4:8]) != trackerId {
			continue
		}
		packet := append([]byte(nil), buf[:n]...)
		if binary.BigEndian.Uint32(packet[0:4]) == udpActionError {
			return nil, false, decodeUDPError(packet)
		}
		return packet, false, nil
	}
}

func decodeUDPConnectResponse(body []byte) (*udpConnectResponse, error) {
	if len(body) < udpConnectResponseSize {
		return nil, &TrackerError{Msg: fmt.Sprintf("invalid connect header, got %d bytes, expected %d bytes", len(body), udpConnectResponseSize)}
	}
	raw := &udpConnectResponse{
		Action:        binary.BigEndian.Uint32(body[0:4]),
		TranscationID: binary.BigEndian.Uint32(body[4:8]),
		ConnectionID:  binary.BigEndian.Uint64(body[8:16]),
	}
	if raw.Action != udpActionConnect {
		return nil, &TrackerError{Msg: fmt.Sprintf("invalid action received for connect, got %d, expected %d", raw.Action, udpActionConnect)}
	}
	return raw, nil
}

func decodeUDPAnnounceResponse(body []byte, family ip.IPFamily) (*AnnounceResponse, error) {
	if len(body) < udpAnnounceHeaderSize {
		return nil, &TrackerError{Msg: fmt.Sprintf("invalid announce header, got %d bytes, expected %d bytes", len(body), udpAnnounceHeaderSize)}
	}
	raw := &udpAnnounceResponse{
		Action:   binary.BigEndian.Uint32(body[0:4]),
		Interval: int32(binary.BigEndian.Uint32(body[8:12])),
		Leechers: int32(binary.BigEndian.Uint32(body[12:16])),
		Seeders:  int32(binary.BigEndian.Uint32(body[16:20])),
		Peers:    body[udpAnnounceHeaderSize:],
	}
	if raw.Action != udpActionAnnounce {
		return nil, &TrackerError{Msg: fmt.Sprintf("invalid action received for announce, got %d, expected %d", raw.Action, udpActionAnnounce)}
	}
	peers, err := peer.DecodePeers(bencode.BencodeString(raw.Peers), family)
	if err != nil {
		return nil, err
	}
	return &AnnounceResponse{
		Interval: time.Duration(raw.Interval) * time.Second,
		Seeders:  int(raw.Seeders),
		Leechers: int(raw.Leechers),
		Peers:    peers,
	}, nil
}

func decodeUDPError(body []byte) error {
	if len(body) < udpErrorHeaderSize {
		return &TrackerError{Msg: fmt.Sprintf("invalid error header, got %d bytes, expected %d bytes", len(body), udpErrorHeaderSize)}
	}
	return &TrackerError{Msg: fmt.Sprintf("udp error, got: %s", string(body[udpErrorHeaderSize:]))}
}

func newUDPConnectRequest() udpRequest {
	id := genUDPKey()
	packet := make([]byte, udpConnectRequestSize)
	binary.BigEndian.PutUint64(packet[0:8], udpProtocolID)
	binary.BigEndian.PutUint32(packet[8:12], udpActionConnect)
	binary.BigEndian.PutUint32(packet[12:16], id)
	return udpRequest{Action: udpActionConnect, Id: id, Packet: packet}
}

func newUDPAnnounceRequest(connID uint64, key uint32, req *TrackerRequest) udpRequest {
	id := genUDPKey()
	numWant := int32(-1)
	if req.NumWant != 0 {
		numWant = req.NumWant
	}
	packet := make([]byte, udpAnnounceRequestSize)
	binary.BigEndian.PutUint64(packet[0:8], connID)
	binary.BigEndian.PutUint32(packet[8:12], udpActionAnnounce)
	binary.BigEndian.PutUint32(packet[12:16], id)
	copy(packet[16:36], req.InfoHash[:])
	copy(packet[36:56], req.Peer.PeerId[:])
	binary.BigEndian.PutUint64(packet[56:64], req.Downloaded)
	binary.BigEndian.PutUint64(packet[64:72], req.Left)
	binary.BigEndian.PutUint64(packet[72:80], req.Uploaded)
	binary.BigEndian.PutUint32(packet[80:84], convertRequestEventToUDP(req.Event))
	binary.BigEndian.PutUint32(packet[84:88], 0)
	binary.BigEndian.PutUint32(packet[88:92], key)
	binary.BigEndian.PutUint32(packet[92:96], uint32(numWant))
	binary.BigEndian.PutUint16(packet[96:98], req.Peer.Port)
	return udpRequest{Action: udpActionAnnounce, Id: id, Packet: packet}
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

// ritorna un uint32 come da BEP 15
func convertRequestEventToUDP(e TrackerEvent) uint32 {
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
