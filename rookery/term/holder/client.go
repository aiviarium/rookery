//go:build linux

package holder

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"time"
)

// Client reaches a holder on its socket.
type Client struct {
	Socket string
}

func (c *Client) dial(ctx context.Context) (*net.UnixConn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return nil, err
	}
	return conn.(*net.UnixConn), nil
}

// send writes a request and reads the answer line, within ctx.
func send(ctx context.Context, conn *net.UnixConn, r *bufio.Reader, req *Request) (*Response, error) {
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(b, '\n')); err != nil {
		return nil, ctxErr(ctx, err)
	}
	line, err := r.ReadBytes('\n')
	if err != nil {
		return nil, ctxErr(ctx, err)
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, fmt.Errorf("the holder answered %q: %w", line, err)
	}
	if resp.Error != nil {
		return nil, resp.Error
	}
	return &resp, nil
}

func ctxErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// Do makes a request and returns its answer.
func (c *Client) Do(ctx context.Context, req *Request) (*Response, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return send(ctx, conn, bufio.NewReader(conn), req)
}

// Attachment is an attach: frames from the holder, frames to it.
type Attachment struct {
	conn   *net.UnixConn
	r      *bufio.Reader
	Info   *Info
	Offset uint64
}

// Attach joins a terminal. Close the attachment to leave.
func (c *Client) Attach(ctx context.Context, req *Request) (*Attachment, error) {
	req.Op = "attach"
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	r := bufio.NewReaderSize(conn, 64<<10)
	resp, err := send(ctx, conn, r, req)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &Attachment{conn: conn, r: r, Info: resp.Info, Offset: resp.Offset}, nil
}

// Next reads the next frame: output, or the end.
func (a *Attachment) Next() (byte, []byte, error) { return ReadFrame(a.r) }

// Send sends a frame: typing, a size, focus or a reply.
func (a *Attachment) Send(kind byte, p []byte) error { return WriteFrame(a.conn, kind, p) }

// Close leaves.
func (a *Attachment) Close() error { return a.conn.Close() }

// Events is the stream of a holder's changes.
type Events struct {
	conn  *net.UnixConn
	dec   *json.Decoder
	Hello *Hello
}

// Events subscribes to the holder's changes. Close it to leave.
func (c *Client) Events(ctx context.Context) (*Events, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	r := bufio.NewReader(conn)
	resp, err := send(ctx, conn, r, &Request{Op: "events"})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &Events{conn: conn, dec: json.NewDecoder(r), Hello: resp.Hello}, nil
}

// Next waits for the next event.
func (e *Events) Next() (Event, error) {
	var ev Event
	err := e.dec.Decode(&ev)
	return ev, err
}

// Close leaves.
func (e *Events) Close() error { return e.conn.Close() }
