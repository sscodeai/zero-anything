package svc

import (
	"errors"
	"os"
	"time"

	"github.com/IBM/sarama"
)

// errKafkaTimeout reports that the broker did not acknowledge within the
// upstream timeout. The original blocks indefinitely on the producer channels,
// which would hang a gated run.
var errKafkaTimeout = errors.New("kafka: broker did not acknowledge in time")

// KafkaProducer publishes the order event. The original builds a sarama async
// producer with a fixed protocol version; this keeps that shape but wraps the
// channel dance behind a Send that reports whether the broker acknowledged.
type KafkaProducer struct {
	producer sarama.AsyncProducer
	topic    string
}

// NewKafkaProducer connects to the broker. Kafka is optional in the original —
// an empty broker address disables the edge entirely — so a connection failure
// here is logged and leaves the producer nil rather than killing the service.
func NewKafkaProducer(broker, topic string) *KafkaProducer {
	cfg := sarama.NewConfig()
	cfg.Producer.Return.Successes = true
	cfg.Producer.Return.Errors = true
	cfg.Producer.RequiredAcks = sarama.WaitForLocal
	cfg.Version = sarama.V3_0_0_0
	// Retries are pinned off: the parity gate compares the multiset of Kafka
	// messages, so a retry that duplicates a message must never happen
	// silently.
	cfg.Producer.Retry.Max = 0

	producer, err := sarama.NewAsyncProducer([]string{broker}, cfg)
	if err != nil {
		_, _ = os.Stderr.WriteString("kafka producer unavailable: " + err.Error() + "\n")
		return nil
	}
	return &KafkaProducer{producer: producer, topic: topic}
}

// Send publishes one protobuf-encoded order and waits for the broker's answer,
// bounded by the upstream timeout.
func (k *KafkaProducer) Send(value []byte, timeout time.Duration) error {
	if k == nil {
		return nil
	}
	msg := &sarama.ProducerMessage{
		Topic: k.topic,
		Value: sarama.ByteEncoder(value),
	}
	select {
	case k.producer.Input() <- msg:
	case <-time.After(timeout):
		return errKafkaTimeout
	}
	select {
	case <-k.producer.Successes():
		return nil
	case err := <-k.producer.Errors():
		return err.Err
	case <-time.After(timeout):
		return errKafkaTimeout
	}
}
