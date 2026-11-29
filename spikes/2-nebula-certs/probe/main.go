// Command probe runs inside the spike's containers:
//
//	probe serve                 answer "ok PORT" on TCP 7000 to 7003
//	probe dial ADDR             connect, print the answer; exit 1 after 3 s without one
//	probe dns SERVER NAME       print the A records of NAME from SERVER (port 53)
package main

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"time"
)

func main() {
	switch os.Args[1] {
	case "serve":
		for _, p := range []string{"7000", "7001", "7002", "7003"} {
			ln, err := net.Listen("tcp", ":"+p)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			go func() {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					fmt.Fprintf(c, "ok %s\n", p)
					_ = c.Close()
				}
			}()
		}
		select {}
	case "dial":
		c, err := net.DialTimeout("tcp", os.Args[2], 3*time.Second)
		if err != nil {
			fmt.Println("refused:", err)
			os.Exit(1)
		}
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		line, err := bufio.NewReader(c).ReadString('\n')
		if err != nil {
			fmt.Println("no answer:", err)
			os.Exit(1)
		}
		fmt.Print(line)
	case "dns":
		r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "udp", net.JoinHostPort(os.Args[2], "53"))
		}}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		out, err := r.LookupHost(ctx, os.Args[3])
		if err != nil {
			fmt.Println("error:", err)
			os.Exit(1)
		}
		fmt.Println(out)
	}
}
