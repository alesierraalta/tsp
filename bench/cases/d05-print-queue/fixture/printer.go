package printqueue

// Printer prints queued jobs within a page budget.
type Printer struct {
	Queue   Queue
	Printed []string
}

// Run prints jobs until the queue is empty or the next job does not fit the budget.
// It returns the number of pages left.
func (p *Printer) Run(budget int) int {
	for {
		if p.Queue.Len() == 0 || p.Queue.jobs[p.Queue.next()].Pages > budget {
			return budget
		}
		job, _ := p.Queue.Pop()
		budget -= job.Pages
		p.Printed = append(p.Printed, job.ID)
	}
}
