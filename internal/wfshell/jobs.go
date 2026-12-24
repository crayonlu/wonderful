package wfshell

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// JobID / JobState / JobInfo.
type JobID string
type JobState string

const (
	JobRunning  JobState = "running"
	JobStopping JobState = "stopping"
	JobDone     JobState = "done"
	JobFailed   JobState = "failed"
	JobKilled   JobState = "killed"
)

type JobInfo struct {
	ID      JobID
	PID     int
	PGID    int
	State   JobState
	Started time.Time
	Ended   time.Time
	// Command is the first line of the launched command, for runtime-state
	// reminders after compaction (a bare job id tells the model nothing).
	Command string
}

// Job wraps one background process.
type Job struct {
	id    JobID
	proc  *process
	start time.Time
	mu    sync.Mutex
	state JobState
	end   time.Time
}

// jobCommand is the launched command, trimmed to one short line so a
// runtime-state reminder stays compact.
func jobCommand(cmd *exec.Cmd) string {
	if cmd == nil || len(cmd.Args) == 0 {
		return ""
	}
	s := strings.Join(cmd.Args, " ")
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 120 {
		s = s[:117] + "..."
	}
	return s
}

func (j *Job) info() JobInfo {
	j.mu.Lock()
	defer j.mu.Unlock()
	return JobInfo{ID: j.id, PID: j.proc.cmd.Process.Pid, PGID: j.proc.pgid, State: j.state, Started: j.start, Ended: j.end,
		Command: jobCommand(j.proc.cmd)}
}

func (j *Job) setState(s JobState) {
	j.mu.Lock()
	j.state = s
	j.mu.Unlock()
}

func (j *Job) stateNow() JobState {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.state
}

func (s *Service) addJob(p *process) JobID {
	s.mu.Lock()
	s.seq++
	id := JobID("job-" + itoa(s.seq))
	j := &Job{id: id, proc: p, start: time.Now(), state: JobRunning}
	if len(s.jobs) >= s.cfg.MaxJobs {
		s.evictLocked()
	}
	s.jobs[id] = j
	s.mu.Unlock()
	go func() {
		<-p.done
		j.mu.Lock()
		if j.state != JobStopping && j.state != JobKilled {
			if p.exitCode == 0 {
				j.state = JobDone
			} else {
				j.state = JobFailed
			}
		}
		j.end = time.Now()
		j.mu.Unlock()
	}()
	return id
}

func (s *Service) evictLocked() {
	var oldest *Job
	for _, j := range s.jobs {
		st := j.stateNow()
		if st != JobDone && st != JobFailed && st != JobKilled {
			continue
		}
		if oldest == nil || j.start.Before(oldest.start) {
			oldest = j
		}
	}
	if oldest != nil {
		delete(s.jobs, oldest.id)
	}
}

// Jobs returns a snapshot sorted by id.
func (s *Service) Jobs() []JobInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]JobInfo, 0, len(s.jobs))
	for _, j := range s.jobs {
		out = append(out, j.info())
	}
	return out
}

func (s *Service) job(id JobID) *Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobs[id]
}

// WaitJob waits for a job and returns its staged output.
func (s *Service) WaitJob(ctx context.Context, id JobID, timeout time.Duration) (*Completed, error) {
	j := s.job(id)
	if j == nil {
		return nil, &wfcore.WFError{Code: wfcore.WF3303, Op: "job_not_found", Msg: "unknown job " + string(id)}
	}
	var timer <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-j.proc.done:
		out, err := j.proc.col.Shape()
		if err != nil {
			return nil, err
		}
		return &Completed{ExitCode: int32(j.proc.exitCode), Output: out, WallMs: uint64(time.Since(j.start).Milliseconds())}, nil
	case <-timer:
		return nil, &wfcore.WFError{Code: wfcore.WF3302, Op: "wait_timeout", Msg: "job is still running"}
	case <-ctx.Done():
		return nil, &wfcore.WFError{Code: wfcore.WF3302, Op: "wait_interrupted", Msg: "job wait interrupted"}
	}
}

// StopJob terminates the job's process group (SIGTERM then SIGKILL).
func (s *Service) StopJob(id JobID) (JobInfo, error) {
	j := s.job(id)
	if j == nil {
		return JobInfo{}, &wfcore.WFError{Code: wfcore.WF3303, Op: "job_not_found", Msg: "unknown job " + string(id)}
	}
	j.setState(JobStopping)
	j.proc.kill(s.cfg.Grace)
	j.mu.Lock()
	j.state = JobKilled
	j.end = time.Now()
	j.mu.Unlock()
	return j.info(), nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
