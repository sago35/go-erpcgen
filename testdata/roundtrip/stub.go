package rtl8720dn

import "encoding/binary"

// The pieces of the driver that the generated client stubs rely on.
// performRequest hands the request to the generated server and keeps the reply as payload.

var (
	payload              [2048]byte
	startWriteMessageBuf [1024]byte
)

const xVersion = 1

type rtl8720dn struct {
	debug bool
	seq   uint64
	h     rpc_calc_handler
	err   error
}

func startWriteMessage(msgType, service, requestNumber, sequence uint32) []byte {
	startWriteMessageBuf[0] = byte(msgType)
	startWriteMessageBuf[1] = byte(requestNumber)
	startWriteMessageBuf[2] = byte(service)
	startWriteMessageBuf[3] = byte(xVersion)
	binary.LittleEndian.PutUint32(startWriteMessageBuf[4:], sequence)
	return startWriteMessageBuf[:8]
}

func (r *rtl8720dn) performRequest(msg []byte) {
	var reply [512]byte
	n, err := serve_rpc_calc(r.h, msg[1], binary.LittleEndian.Uint32(msg[4:]), msg[8:], reply[:])
	r.err = err
	clear(payload[:])
	copy(payload[:], reply[:n])
}

func (r *rtl8720dn) read() {}
