package provision

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"

	"marmot/internal/handoff"
)

func (op Operation) removesEntry() bool {
	if op.Next == nil {
		return false
	}
	for _, h := range op.Before.Plan.Entries {
		if !op.Next.has(h.ID) {
			return true
		}
	}
	return false
}

// Prepare the receiving supervisors before redirecting any public socket.
// No private key is retained in the controller's recovery journal.
func (op Operation) prepareHandoff(ctx context.Context, g generationRemote) ([]byte, error) {
	if !op.removesEntry() {
		return nil, nil
	}
	client, server, err := credentials("handoff")
	if err != nil {
		return nil, err
	}
	spec := func(f files) handoff.Spec {
		return handoff.Spec{Token: op.Token, CA: f["ca.pem"], Certificate: f["cert.pem"], Key: f["key.pem"]}
	}
	sender := spec(client)
	for _, h := range op.Next.Entries {
		receiver := spec(server)
		receiver.Listen = net.JoinHostPort(h.IP, strconv.Itoa(int(op.Next.TransportPort)))
		data, err := json.Marshal(receiver)
		if err != nil {
			return nil, err
		}
		port, err := g.step(ctx, h, op, "receive-gen", data)
		if err != nil {
			return nil, err
		}
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, errors.New("invalid entry handoff port")
		}
		sender.Targets = append(sender.Targets, net.JoinHostPort(h.IP, port))
	}
	return json.Marshal(sender)
}
