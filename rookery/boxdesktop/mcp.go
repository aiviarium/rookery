package boxdesktop

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
)

var protocolVersions = []string{"2024-11-05", "2025-03-26", "2025-06-18"}

type m = map[string]any

func rpcError(id json.RawMessage, code int, message string) m {
	return m{"jsonrpc": "2.0", "id": id, "error": m{"code": code, "message": message}}
}

// Handle answers one JSON-RPC request; nil for a notification.
func (d *Desktop) Handle(ctx context.Context, line []byte) any {
	var req map[string]json.RawMessage
	if err := json.Unmarshal(line, &req); err != nil {
		var v any
		if json.Unmarshal(line, &v) != nil {
			return rpcError(json.RawMessage("null"), -32700, "Parse error")
		}
		return rpcError(json.RawMessage("null"), -32600, "Invalid request")
	}
	id, ok := req["id"]
	if !ok {
		return nil
	}
	params := map[string]json.RawMessage{}
	if raw, ok := req["params"]; ok {
		if err := json.Unmarshal(raw, &params); err != nil || params == nil {
			return rpcError(id, -32602, "params must be an object")
		}
	}
	var method string
	_ = json.Unmarshal(req["method"], &method)
	var result any
	switch method {
	case "initialize":
		var asked string
		_ = json.Unmarshal(params["protocolVersion"], &asked)
		version := protocolVersions[0]
		for _, v := range protocolVersions {
			if v == asked {
				version = v
			}
		}
		result = m{"protocolVersion": version, "capabilities": m{"tools": m{}}, "serverInfo": m{"name": "box", "version": Version}}
	case "ping":
		result = m{}
	case "tools/list":
		result = m{"tools": toolList()}
	case "tools/call":
		result = d.call(ctx, params)
	default:
		return rpcError(id, -32601, "Method not found")
	}
	return m{"jsonrpc": "2.0", "id": id, "result": result}
}

func toolList() []m {
	list := make([]m, 0, len(Tools))
	for _, t := range Tools {
		props, required := m{}, []string{}
		for _, pr := range t.Props {
			schema := m{"type": pr.Type}
			if pr.Items != "" {
				schema["items"] = m{"type": pr.Items}
			}
			props[pr.Name] = schema
			if pr.Required {
				required = append(required, pr.Name)
			}
		}
		list = append(list, m{"name": t.Name, "description": t.Description, "inputSchema": m{
			"type": "object", "properties": props, "required": required, "additionalProperties": false}})
	}
	return list
}

func (d *Desktop) call(ctx context.Context, params map[string]json.RawMessage) m {
	var name string
	_ = json.Unmarshal(params["name"], &name)
	args := Args{}
	if raw, ok := params["arguments"]; ok {
		dec := json.NewDecoder(bytesReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&args); err != nil || args == nil {
			args = nil
		}
	}
	res, err := d.Perform(ctx, name, args)
	if err != nil {
		return m{"isError": true, "content": []m{{"type": "text", "text": err.Error()}}}
	}
	return m{"content": res.content()}
}

// content is the MCP content blocks of a result: an image, then its size
// and scale as text, or the text and then each of several images.
func (r *Result) content() []m {
	if r.Image != nil {
		meta, _ := json.Marshal(m{"width": r.Width, "height": r.Height, "scale": r.Scale})
		return []m{
			{"type": "image", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(r.Image)},
			{"type": "text", "text": string(meta)},
		}
	}
	if len(r.Images) == 0 {
		return []m{{"type": "text", "text": r.Text}}
	}
	list := []m{{"type": "text", "text": r.Text}}
	for _, b := range r.Images {
		list = append(list, m{"type": "image", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(b)})
	}
	return list
}

// ServeMCP serves the tools as newline-delimited JSON-RPC 2.0 on in and out
// until in ends.
func ServeMCP(in io.Reader, out io.Writer) error {
	return New().ServeMCP(context.Background(), in, out)
}

// ServeMCP serves the tools as newline-delimited JSON-RPC 2.0 until in ends.
func (d *Desktop) ServeMCP(ctx context.Context, in io.Reader, out io.Writer) error {
	r := bufio.NewReaderSize(in, 1<<16)
	enc := json.NewEncoder(out)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytesTrim(line)) > 0 {
			if reply := d.Handle(ctx, line); reply != nil {
				if werr := enc.Encode(reply); werr != nil {
					return werr
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
