// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package pdque

import (
	"bytes"
	"encoding/gob"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/afero"
	"go.mondoo.com/cnspec/internal/privatedir"
)

const (
	jobFileExt     = ".job"
	tempFileExt    = ".tmp"
	tempFilePrefix = "."
)

var ErrQueueClosed = errors.New("queue is closed")
var ErrNoJobs = errors.New("no jobs in queue")
var ErrQueueFull = errors.New("queue is full")

// ErrUnableToDecode is returned when an object cannot be decoded.
type ErrUnableToDecode struct {
	Path string
	Err  error
}

func (e ErrUnableToDecode) Error() string {
	return fmt.Sprintf("object in file %s cannot be decoded: %s", e.Path, e.Err)
}

type Queue struct {
	Name string
	path string
	// dir is the directory at path. All jobs are read and written through it.
	dir     *os.Root
	mu      sync.Mutex
	closed  bool
	cond    *sync.Cond
	builder func() any
	maxSize int
}

// New opens the queue in the directory at path and creates the directory if it
// does not exist. Only the current user can access the directory; New refuses
// one that belongs to another user or that others can write to.
func New(name string, path string, maxSize int, builder func() any) (*Queue, error) {
	dir, err := openDir(path)
	if err != nil {
		return nil, err
	}

	que := &Queue{
		Name:    name,
		path:    path,
		dir:     dir,
		builder: builder,
		maxSize: maxSize,
	}
	que.cond = sync.NewCond(&que.mu)

	return que, nil
}

func NewOrOpen(name string, path string, maxSize int, builder func() any) (*Queue, error) {
	return New(name, path, maxSize, builder)
}

// Open is New for a directory that must exist.
func Open(name string, path string, maxSize int, builder func() any) (*Queue, error) {
	if _, err := os.Lstat(path); err != nil {
		return nil, err
	}
	return New(name, path, maxSize, builder)
}

func openDir(path string) (*os.Root, error) {
	overlyPermissive, err := isOverlyPermissive(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil && overlyPermissive {
		return nil, errors.New("path is overly permissive, make sure it is not writable to others or the group: " + path)
	}
	return privatedir.Open(path)
}

// checkDir makes sure that q.dir is still the directory at q.path. A cleanup of
// temporary files can remove an idle queue's directory, so it is created again
// if it is gone.
func (q *Queue) checkDir() error {
	if privatedir.Same(q.dir, q.path) {
		return nil
	}
	dir, err := openDir(q.path)
	if err != nil {
		return err
	}
	_ = q.dir.Close()
	q.dir = dir
	return nil
}

func (q *Queue) files() ([]os.DirEntry, error) {
	return fs.ReadDir(q.dir.FS(), ".")
}

// Close safely shuts down the queue, ensuring all resources are released.
func (q *Queue) Close() error {
	q.mu.Lock()
	defer q.mu.Unlock()

	// If the queue is already closed, return an error or just exit.
	if q.closed {
		return ErrQueueClosed
	}

	// Clean up temporary files.
	files, err := q.files()
	if err != nil {
		return err
	}
	for _, file := range files {
		if strings.HasPrefix(file.Name(), tempFilePrefix) {
			err := q.dir.Remove(file.Name())
			if err != nil {
				return err
			}
		}
	}

	// Set the queue as closed to prevent further operations.
	q.closed = true
	_ = q.dir.Close()

	// Wake up all goroutines waiting on the condition variable before closing the queue.
	q.cond.Broadcast()

	return nil
}

func (q *Queue) Enqueue(obj any) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closed {
		return ErrQueueClosed
	}

	if err := q.checkDir(); err != nil {
		return err
	}

	// Check if the queue size has reached the maxSize
	if q.maxSize > 0 {
		size, err := q.currentSize()
		if err != nil {
			return err // Handle or return the error
		}
		if size >= q.maxSize {
			return ErrQueueFull // Or handle as needed
		}
	}

	// Find the next available filename
	filename, err := q.nextAvailableFilename()
	if err != nil {
		return err
	}

	tempPath := tempFilePrefix + filename + tempFileExt
	finalPath := filename + jobFileExt

	// Encode the struct to a byte buffer
	var buff bytes.Buffer
	enc := gob.NewEncoder(&buff)
	if err := enc.Encode(obj); err != nil {
		return err
	}

	// Write to a temporary file
	err = q.dir.WriteFile(tempPath, buff.Bytes(), 0o600)
	if err != nil {
		return err
	}

	// Rename the temporary file to its final name
	err = q.dir.Rename(tempPath, finalPath)
	if err != nil {
		return err
	}

	// After successfully enqueueing a job, wake up one of the waiting goroutines, if any.
	q.cond.Broadcast()

	return nil
}

func (q *Queue) Dequeue() (any, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closed {
		return nil, ErrQueueClosed
	}

	return q.dequeueJob()
}

func (q *Queue) DequeueBlock() (any, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	for {
		if q.closed {
			return nil, ErrQueueClosed
		}

		obj, err := q.dequeueJob()
		if err != nil {
			if errors.Is(err, ErrNoJobs) {
				// No jobs in queue, wait for a new job to be enqueued
				q.cond.Wait()
			} else {
				return nil, err
			}
		} else {
			return obj, nil
		}
	}
}

// dequeueJob tries to dequeue a job from the queue without waiting.
// It returns an ErrNoJobs error if there are no jobs to dequeue.
func (q *Queue) dequeueJob() (any, error) {
	if err := q.checkDir(); err != nil {
		return nil, err
	}

	files, err := q.files()
	if err != nil {
		return nil, err
	}

	// Sort job files by name (which is the timestamp)
	sort.Slice(files, func(i, j int) bool {
		return files[i].Name() < files[j].Name()
	})

	for _, file := range files {
		if filepath.Ext(file.Name()) == jobFileExt {
			jobPath := file.Name()

			data, err := q.dir.ReadFile(jobPath)
			if err != nil {
				return nil, err
			}

			// Decode the bytes into an object
			obj := q.builder()
			if err := gob.NewDecoder(bytes.NewReader(data)).Decode(obj); err != nil {
				return nil, ErrUnableToDecode{
					Path: q.path,
					Err:  err,
				}
			}

			// Remove the job file
			if err := q.dir.Remove(jobPath); err != nil {
				return nil, err
			}

			return obj, nil
		}
	}

	return nil, ErrNoJobs // Custom error to indicate no jobs are available
}

func (q *Queue) nextAvailableFilename() (string, error) {
	timestamp := time.Now().UnixNano()
	filename := strconv.FormatInt(timestamp, 10)
	for {
		_, err := os.Stat(filepath.Join(q.path, filename+jobFileExt))
		if os.IsNotExist(err) {
			break
		} else if err != nil {
			return "", err
		} else {
			timestamp++
			filename = strconv.FormatInt(timestamp, 10)
		}
	}
	return filename, nil
}

// check the currentSize of the queue
// We do a lot of disk operations here, could find a more performant approach
func (q *Queue) currentSize() (int, error) {
	files, err := q.files()
	if err != nil {
		return 0, err
	}

	count := 0
	for _, file := range files {
		if filepath.Ext(file.Name()) == jobFileExt {
			count++
		}
	}
	return count, nil
}

func isOverlyPermissive(path string) (bool, error) {
	stat, err := afero.NewOsFs().Stat(path)
	if err != nil {
		return true, fmt.Errorf("failed to analyze %s: %w", path, err)
	}
	mode := stat.Mode()
	if mode&0o022 != 0 {
		return true, nil
	}
	return false, nil
}
