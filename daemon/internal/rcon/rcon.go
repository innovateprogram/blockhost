package rcon

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

const (
	typeAuth     = 3
	typeCommand  = 2
	typeResponse = 0
)

var ErrAuth = errors.New("rcon authentication failed")

type Client struct {
	mu   sync.Mutex
	conn net.Conn
	id   int32
}

func Dial(addr, password string, timeout time.Duration) (*Client, error) {
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn}
	conn.SetDeadline(time.Now().Add(timeout))
	id, err := c.send(typeAuth, password)
	if err != nil {
		conn.Close()
		return nil, err
	}
	for {
		rid, typ, _, err := c.read()
		if err != nil {
			conn.Close()
			return nil, err
		}
		if rid == -1 {
			conn.Close()
			return nil, ErrAuth
		}
		if typ == typeCommand && rid == id {
			break
		}
	}
	conn.SetDeadline(time.Time{})
	return c, nil
}

func (c *Client) Close() error {
	return c.conn.Close()
}

func (c *Client) Command(cmd string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conn.SetDeadline(time.Now().Add(5 * time.Second))
	defer c.conn.SetDeadline(time.Time{})
	id, err := c.send(typeCommand, cmd)
	if err != nil {
		return "", err
	}
	for {
		rid, typ, body, err := c.read()
		if err != nil {
			return "", err
		}
		if rid == id && typ == typeResponse {
			return body, nil
		}
	}
}

func (c *Client) send(typ int32, body string) (int32, error) {
	c.id++
	id := c.id
	var buf bytes.Buffer
	binary.Write(&buf, binary.LittleEndian, int32(len(body)+10))
	binary.Write(&buf, binary.LittleEndian, id)
	binary.Write(&buf, binary.LittleEndian, typ)
	buf.WriteString(body)
	buf.Write([]byte{0, 0})
	_, err := c.conn.Write(buf.Bytes())
	return id, err
}

func (c *Client) read() (int32, int32, string, error) {
	var size int32
	if err := binary.Read(c.conn, binary.LittleEndian, &size); err != nil {
		return 0, 0, "", err
	}
	if size < 10 || size > 1<<20 {
		return 0, 0, "", errors.New("invalid rcon packet size")
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(c.conn, data); err != nil {
		return 0, 0, "", err
	}
	id := int32(binary.LittleEndian.Uint32(data[0:4]))
	typ := int32(binary.LittleEndian.Uint32(data[4:8]))
	body := string(bytes.TrimRight(data[8:], "\x00"))
	return id, typ, body, nil
}
