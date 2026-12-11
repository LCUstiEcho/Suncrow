package agent

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/LCUstiEcho/suncrow-legacy-agent/link"
)

const controlSeqFile = "control.seq"

// controlSequencer is the agent's durable high-water mark for panel control
// messages. It is advanced only after a message has been processed (including
// a definitive rejection), before the ack is written.
type controlSequencer struct {
	mu   sync.Mutex
	path string
	last uint64
}

func loadControlSequencer(dataDir string) (*controlSequencer, error) {
	seq := &controlSequencer{path: filepath.Join(dataDir, controlSeqFile)}
	raw, err := os.ReadFile(seq.path)
	if errors.Is(err, os.ErrNotExist) {
		return seq, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read control sequence: %w", err)
	}
	value, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("parse control sequence: %w", err)
	}
	seq.last = value
	return seq, nil
}

func (s *controlSequencer) Last() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// accept classifies a message without changing state. An empty result means
// the message is the next expected sequence (or a legacy unsequenced message).
func (s *controlSequencer) accept(value uint64) string {
	if value == 0 {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case value <= s.last:
		return "duplicate"
	case s.last == math.MaxUint64 || value != s.last+1:
		return link.ControlOutOfOrder
	default:
		return ""
	}
}

func (s *controlSequencer) commit(value uint64) error {
	if value == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if value <= s.last {
		return nil
	}
	if value != s.last+1 {
		return fmt.Errorf("control seq %d does not follow %d", value, s.last)
	}
	if s.path == "" {
		s.last = value
		return nil
	}
	if err := writePrivateFile(s.path, []byte(fmt.Sprintf("%d\n", value))); err != nil {
		return err
	}
	s.last = value
	return nil
}

// commitResync advances the durable watermark across a state snapshot. The
// panel only emits a snapshot after it has healed its own sequence, so a gap
// here means the agent must replace state rather than reject the message as
// out of order.
func (s *controlSequencer) commitResync(value uint64) error {
	if value == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if value <= s.last {
		return nil
	}
	if s.path == "" {
		s.last = value
		return nil
	}
	if err := writePrivateFile(s.path, []byte(fmt.Sprintf("%d\n", value))); err != nil {
		return err
	}
	s.last = value
	return nil
}
