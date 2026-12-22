package usage

import "runtime"

// maxParsers caps the transcripts read at once. Each reader can hold a line of
// maxLineBytes, so this bounds memory as well as load.
const maxParsers = 8

// parseJob is one transcript to read, and what reading it gave.
type parseJob struct {
	path, project, id string
	past              bool // older than the window: read for the durable record alone
	observed          bool // the durable record wants this one
	stats             *Stats
	session           string
	done              chan struct{}
}

// parseInOrder runs parse on every job, several at a time, and fold on each one
// in the order given, on the calling goroutine. The order is what keeps --json
// the same from one run to the next, whichever file finishes first.
func parseInOrder(jobs []*parseJob, parse, fold func(*parseJob)) {
	for _, job := range jobs {
		job.done = make(chan struct{})
	}
	queue := make(chan *parseJob)
	for range min(runtime.GOMAXPROCS(0), maxParsers, len(jobs)) {
		go func() {
			for job := range queue {
				parse(job)
				close(job.done)
			}
		}()
	}
	go func() {
		for _, job := range jobs {
			queue <- job
		}
		close(queue)
	}()
	for _, job := range jobs {
		<-job.done
		fold(job)
		job.stats = nil // folded in: a large corpus must not hold every file's counts
	}
}
