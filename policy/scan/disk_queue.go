// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy/scan/pdque"
	"google.golang.org/protobuf/proto"
)

type diskQueueConfig struct {
	dir      string
	filename string
	maxSize  int
	sync     bool
}

var defaultDqueConfig = diskQueueConfig{
	dir:      "/tmp/cnspec-queue", // TODO: consider configurable path
	filename: "disk-queue",
	maxSize:  50000,
	sync:     false,
}

// popRetryDelay is the wait between attempts to read a queue that fails.
const popRetryDelay = time.Second

// queueMsg is the being stored in disk queue
type queueMsg struct {
	Ts      time.Time
	Payload queuePayload
}

// queuePayload hold the data for the job
type queuePayload struct {
	ScanJob []byte // proto encoded scan job
}

type diskQueueClient struct {
	queue   *pdque.Queue
	once    sync.Once
	wg      sync.WaitGroup
	entries chan Job
	handler func(job *Job)
}

func diskQueueEntryBuilder() any {
	return &queueMsg{}
}

// newDqueClient creates a new dque client which stores scan job events on disk
// It is a First In First Out (FIFO) queue
//
// To push a scan job onto the queue, just place a new *ScanJob onto go channel
// dqueClient.Channel() <- *job
func newDqueClient(config diskQueueConfig, handler func(job *Job)) (*diskQueueClient, error) {
	var err error

	q := &diskQueueClient{
		handler: handler,
	}

	q.queue, err = pdque.NewOrOpen(config.filename, config.dir, config.maxSize, diskQueueEntryBuilder)
	if err != nil {
		// The directory has a fixed name in a shared place, so something else
		// can already be there. The service still starts; only jobs left in the
		// queue when it stops are not picked up by the next run.
		dir, tmpErr := os.MkdirTemp("", "cnspec-queue-")
		if tmpErr != nil {
			return nil, fmt.Errorf("cannot create queue directory: %w", errors.Join(err, tmpErr))
		}
		log.Warn().Err(err).Str("dir", dir).Msg("cannot use the default scan queue directory, queued jobs will not survive a restart")
		q.queue, err = pdque.NewOrOpen(config.filename, dir, config.maxSize, diskQueueEntryBuilder)
		if err != nil {
			return nil, err
		}
	}

	q.entries = make(chan Job)

	q.wg.Add(2)
	go q.pusher()
	go q.popper()
	return q, nil
}

// Stop closes the client
func (c *diskQueueClient) Stop() {
	c.once.Do(func() {
		close(c.entries)
		c.queue.Close()
		c.wg.Wait()
	})
}

func (c *diskQueueClient) Channel() chan<- Job {
	return c.entries
}

// pusher iterates over all new ScanJob events and places them into the disk queue
func (c *diskQueueClient) pusher() {
	defer c.wg.Done()
	for sj := range c.entries {

		// we marshal the scan job since dque uses gob marshaling which would fail otherwise
		data, err := proto.Marshal(&sj)
		if err != nil {
			log.Warn().Err(err).Msg("cannot marshal scan job")
			continue
		}

		err = c.queue.Enqueue(&queueMsg{time.Now(), queuePayload{
			ScanJob: data,
		}})
		if err != nil {
			log.Warn().Err(err).Msg("cannot push scan job on disk queue")
		}
	}
}

// popper reads from the disk queue and runs the handle function per event
func (c *diskQueueClient) popper() {
	defer c.wg.Done()
	for {
		// pop next item from queue
		entry, err := c.queue.DequeueBlock()
		if err != nil {
			switch err {
			case pdque.ErrQueueClosed:
				return
			default:
				log.Error().Err(err).Msg("could not pop job from disk queue")
				// The next attempt most likely fails for the same reason.
				time.Sleep(popRetryDelay)
				continue
			}
		}

		// convert the event into our own event
		record, ok := entry.(*queueMsg)
		if !ok {
			log.Error().Msg("invalid type stored in queue")
			continue
		}

		// unmarshal the protobuf content into scan job and run handler
		var scanJob Job
		err = proto.Unmarshal(record.Payload.ScanJob, &scanJob)
		if err != nil {
			log.Error().Err(err).Msg("could not unmarshal the scan job")
			continue
		}
		c.handler(&scanJob)
	}
}
