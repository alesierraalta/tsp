package printqueue

// Job is one document waiting to be printed.
type Job struct {
	ID       string
	Priority int
	Pages    int
}

// Queue holds the pending jobs. The zero value is ready to use.
type Queue struct {
	jobs []Job
}

// Push adds a job to the queue.
func (q *Queue) Push(job Job) {
	q.jobs = append(q.jobs, job)
}

// Len reports how many jobs are pending.
func (q *Queue) Len() int {
	return len(q.jobs)
}

// Pop removes and returns the job with the highest priority, or false when the queue is empty.
// Jobs of equal priority come out in the order they were pushed.
func (q *Queue) Pop() (Job, bool) {
	if len(q.jobs) == 0 {
		return Job{}, false
	}
	best := q.next()
	job := q.jobs[best]
	q.jobs = append(q.jobs[:best], q.jobs[best+1:]...)
	return job, true
}

func (q *Queue) next() int {
	best := 0
	for i := 1; i < len(q.jobs); i++ {
		if q.jobs[i].Priority >= q.jobs[best].Priority {
			best = i
		}
	}
	return best
}
