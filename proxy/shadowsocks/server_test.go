package shadowsocks_test

import (
	"context"
	gonet "net"
	"testing"
	"time"

	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core/runtime"
	"github.com/xtls/xray-core/proxy/shadowsocks"
	"github.com/xtls/xray-core/testing/dispatchtest"
)

type udpEcho struct{ dispatchtest.Handler }

func (*udpEcho) Dispatch(_ context.Context, link *buf.Link) {
	_ = buf.Copy(link.Reader, link.Writer)
}

func TestRemoveUserClosesUDPSessions(t *testing.T) {
	ctx := runtime.ContextWithInstance(t.Context(), new(runtime.Instance))
	server, err := shadowsocks.NewServer(ctx, &shadowsocks.ServerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	d := dispatchtest.New(t, new(udpEcho))
	users := []*protocol.MemoryUser{{Email: "first@example.org"}, {Email: "second@example.org"}}
	for _, user := range users {
		user.Account = toAccount(&shadowsocks.Account{Password: user.Email, CipherType: shadowsocks.CipherType_AES_128_GCM})
		if err := server.AddUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	clients := make([]gonet.Conn, 3)
	done := make([]chan error, len(clients))
	for i := range clients {
		client, conn := gonet.Pipe()
		defer client.Close()
		defer conn.Close()
		clients[i] = client
		done[i] = make(chan error, 1)
		inbound := new(session.Inbound)
		if i == 1 {
			inbound.User = users[0]
		}
		sessionCtx := session.ContextWithInbound(ctx, inbound)
		go func() { done[i] <- server.Process(sessionCtx, net.Network_UDP, conn, d) }()
	}
	send := func(client gonet.Conn, user *protocol.MemoryUser) {
		t.Helper()
		packet, err := shadowsocks.EncodeUDPPacket(&protocol.RequestHeader{User: user, Address: net.LocalHostIP, Port: 53}, []byte("probe"))
		if err != nil {
			t.Fatal(err)
		}
		defer packet.Release()
		client.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := client.Write(packet.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	probe := func(client gonet.Conn, user *protocol.MemoryUser) {
		t.Helper()
		send(client, user)
		reader := shadowsocks.UDPReader{Reader: client, User: user}
		mb, err := reader.ReadMultiBuffer()
		if err != nil {
			t.Fatal(err)
		}
		defer buf.ReleaseMulti(mb)
		if len(mb) != 1 || string(mb[0].Bytes()) != "probe" {
			t.Fatal("unexpected UDP echo")
		}
	}
	probe(clients[0], users[0])
	// A preselected user must reject a different user's first packet.
	send(clients[1], users[1])
	probe(clients[1], users[0])
	probe(clients[2], users[1])
	if err := server.RemoveUser(ctx, users[0].Email); err != nil {
		t.Fatal(err)
	}
	for _, result := range done[:2] {
		select {
		case err := <-result:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("removing the user left a UDP reader blocked")
		}
	}
	probe(clients[2], users[1])
}
