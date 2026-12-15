package grpcpool

import (
	"testing"

	rpc "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
)

func TestReleaseEndpointRemovesPooledConnection(t *testing.T) {
	for host, key := range map[string]string{
		"::1":          "[::1]:5921",
		"127.0.0.1":    "127.0.0.1:5921",
		"node.example": "node.example:5921",
	} {
		t.Run(host, func(t *testing.T) {
			// A new idle client does not perform network I/O.
			conn, err := grpc.NewClient("passthrough:///"+key, grpc.WithTransportCredentials(insecure.NewCredentials()))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { conn.Close() })
			client := rpc.NewTaskClient(conn)
			pool := &GRPCPool{conns: map[string]*Client{key: {conn: conn, rpcClient: client}}}
			if got, err := pool.GetEndpoint(host, 5921); err != nil || got != client {
				t.Fatalf("acquire did not reuse the existing pooled client: %v", err)
			}
			pool.ReleaseEndpoint(host, 5921)
			if _, exists := pool.conns[key]; exists || conn.GetState() != connectivity.Shutdown {
				t.Fatal("release must remove the pooled entry and close its connection")
			}
		})
	}
}
