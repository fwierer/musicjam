// Package events connects membership publishers and Core subscribers through RabbitMQ.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"sync"
	"time"

	"github.com/FullStackKlerant/musicjam/backend/membership"
	amqp "github.com/rabbitmq/amqp091-go"
)

const Exchange = "membership.changes"
const Queue = "musicjam.membership.changes"

// State contains private session identities and only travels on the internal network.
type Change struct {
	ID       string              `json:"id"`
	Type     string              `json:"type"`
	RoomCode string              `json:"roomCode"`
	State    membership.Snapshot `json:"state"`
}

func connect(endpoint string) (*amqp.Connection, *amqp.Channel, error) {
	conn, err := amqp.DialConfig(endpoint, amqp.Config{Heartbeat: 10 * time.Second, Dial: amqp.DefaultDial(5 * time.Second)})
	if err != nil {
		return nil, nil, err
	}
	ch, err := conn.Channel()
	if err == nil {
		err = topology(ch)
	}
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	return conn, ch, nil
}

// Both sides declare the durable binding so events also queue before Core starts.
func topology(ch *amqp.Channel) error {
	if err := ch.ExchangeDeclare(Exchange, "topic", true, false, false, false, nil); err != nil {
		return err
	}
	if _, err := ch.QueueDeclare(Queue, true, false, false, false, nil); err != nil {
		return err
	}
	return ch.QueueBind(Queue, "member.*", Exchange, false, nil)
}

type Publisher struct {
	mu       sync.Mutex
	endpoint string
	conn     *amqp.Connection
	ch       *amqp.Channel
}

func NewPublisher(endpoint string) *Publisher { return &Publisher{endpoint: endpoint} }

func (p *Publisher) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.close()
}

func (p *Publisher) close() {
	if p.conn != nil {
		p.conn.Close()
	}
	p.conn, p.ch = nil, nil
}

// A change stays in Membership's disk outbox until RabbitMQ confirms persistence.
func (p *Publisher) Publish(ctx context.Context, change Change) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn == nil || p.conn.IsClosed() {
		conn, ch, err := connect(p.endpoint)
		if err != nil {
			return err
		}
		if err = ch.Confirm(false); err != nil {
			conn.Close()
			return err
		}
		p.conn, p.ch = conn, ch
	}
	body, err := json.Marshal(change)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	confirmation, err := p.ch.PublishWithDeferredConfirmWithContext(ctx, Exchange, change.Type, false, false, amqp.Publishing{
		ContentType: "application/json", DeliveryMode: amqp.Persistent, MessageId: change.ID, Type: change.Type, Body: body,
	})
	if err == nil {
		var accepted bool
		accepted, err = confirmation.WaitContext(ctx)
		if err == nil && !accepted {
			err = errors.New("broker rejected membership change")
		}
	}
	if err != nil {
		p.close()
	}
	return err
}

// Subscribe reconnects after outages. Messages are acknowledged only after apply.
func Subscribe(ctx context.Context, endpoint string, apply func(Change) error) {
	for ctx.Err() == nil {
		err := consume(ctx, endpoint, apply)
		if ctx.Err() != nil {
			return
		}
		// Avoid logging connection errors: AMQP URLs can include credentials.
		if err != nil {
			log.Print("membership subscription disconnected; retrying")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func consume(ctx context.Context, endpoint string, apply func(Change) error) error {
	conn, ch, err := connect(endpoint)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err = ch.Qos(1, 0, false); err != nil {
		return err
	}
	deliveries, err := ch.ConsumeWithContext(ctx, Queue, "", false, false, false, false, nil)
	if err != nil {
		return err
	}
	log.Print("membership subscription active: membership.changes -> musicjam.membership.changes")
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case delivery, ok := <-deliveries:
			if !ok {
				return net.ErrClosed
			}
			var change Change
			if err := json.Unmarshal(delivery.Body, &change); err != nil || !change.Valid() {
				log.Print("discarding invalid membership change")
				delivery.Reject(false)
				continue
			}
			if err := apply(change); err != nil {
				delivery.Nack(false, true)
				return err
			}
			if err := delivery.Ack(false); err != nil {
				return err
			}
		}
	}
}

func (c Change) Valid() bool {
	if c.Type != "member.added" && c.Type != "member.updated" && c.Type != "member.removed" {
		return false
	}
	_, hostExists := c.State.Members[c.State.HostID]
	return c.ID != "" && c.RoomCode != "" && c.State.Revision > 0 && c.State.HostID != "" && hostExists
}
