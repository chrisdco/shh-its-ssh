package main

import (
	"fmt"
	"math/rand"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// ── Easter eggs ───────────────────────────────────────────────────────────────
// Two hidden surprises live on the landing page, each triggered by typing a
// secret key sequence (nothing is advertised in the UI):
//   - the Konami code (↑ ↑ ↓ ↓ ← → ← → b a) opens a hidden message screen
//   - typing "snake" launches a small playable Snake game

var (
	konamiCode = []string{"up", "up", "down", "down", "left", "right", "left", "right", "b", "a"}
	snakeCode  = []string{"s", "n", "a", "k", "e"}
)

// endsWith reports whether the tail of log matches seq exactly.
func endsWith(log, seq []string) bool {
	if len(log) < len(seq) {
		return false
	}
	tail := log[len(log)-len(seq):]
	for i := range seq {
		if tail[i] != seq[i] {
			return false
		}
	}
	return true
}

type snakeTickMsg struct {
	epoch int
}

func snakeTick(epoch int) tea.Cmd {
	return tea.Tick(110*time.Millisecond, func(_ time.Time) tea.Msg {
		return snakeTickMsg{epoch: epoch}
	})
}

// startSnake initialises a fresh game sized to the terminal and starts its loop
// under a new epoch (which also retires any landing-page animation loop).
func (m model) startSnake() (model, tea.Cmd) {
	m.snake = newSnake(clamp(m.width-8, 16, 40), clamp(m.height-9, 8, 18))
	m.page = pageSnake
	m.tickEpoch++
	return m, snakeTick(m.tickEpoch)
}

type point struct{ x, y int }

type snakeState struct {
	w, h    int
	body    []point // body[0] is the head
	dir     point
	pendDir point // direction applied at the next step (buffered input)
	food    point
	score   int
	dead    bool
}

func newSnake(w, h int) *snakeState {
	cx, cy := w/2, h/2
	s := &snakeState{
		w:       w,
		h:       h,
		dir:     point{1, 0},
		pendDir: point{1, 0},
		body:    []point{{cx, cy}, {cx - 1, cy}, {cx - 2, cy}},
	}
	s.placeFood()
	return s
}

func (s *snakeState) placeFood() {
	for {
		f := point{rand.Intn(s.w), rand.Intn(s.h)}
		onSnake := false
		for _, p := range s.body {
			if p == f {
				onSnake = true
				break
			}
		}
		if !onSnake {
			s.food = f
			return
		}
	}
}

// turn buffers a direction change, ignoring 180° reversals into the snake.
func (s *snakeState) turn(d point) {
	if d.x == -s.dir.x && d.y == -s.dir.y {
		return
	}
	s.pendDir = d
}

func (s *snakeState) step() {
	if s.dead {
		return
	}
	s.dir = s.pendDir
	head := s.body[0]
	next := point{head.x + s.dir.x, head.y + s.dir.y}

	// Wall collision.
	if next.x < 0 || next.x >= s.w || next.y < 0 || next.y >= s.h {
		s.dead = true
		return
	}
	// Self collision (the tail tip is about to move out of the way).
	for i, p := range s.body {
		if i == len(s.body)-1 {
			continue
		}
		if p == next {
			s.dead = true
			return
		}
	}

	s.body = append([]point{next}, s.body...)
	if next == s.food {
		s.score++
		s.placeFood()
	} else {
		s.body = s.body[:len(s.body)-1]
	}
}

func (m model) viewSnake() string {
	s, st := m.snake, m.styles
	grid := make([][]rune, s.h)
	for y := range grid {
		grid[y] = make([]rune, s.w)
		for x := range grid[y] {
			grid[y][x] = ' '
		}
	}
	grid[s.food.y][s.food.x] = '◆'
	for i, p := range s.body {
		if i == 0 {
			grid[p.y][p.x] = '█'
		} else {
			grid[p.y][p.x] = '▓'
		}
	}

	var b strings.Builder
	b.WriteString("\n" + st.name.Render("Snake") + st.dim.Render(fmt.Sprintf("  score %d", s.score)) + "\n")
	b.WriteString(st.dim.Render("┌"+strings.Repeat("─", s.w)+"┐") + "\n")
	for y := range grid {
		b.WriteString(st.dim.Render("│") + st.name.Render(string(grid[y])) + st.dim.Render("│") + "\n")
	}
	b.WriteString(st.dim.Render("└"+strings.Repeat("─", s.w)+"┘") + "\n")
	if s.dead {
		b.WriteString("\n" + st.name.Render("game over") + "  " + m.hints("r", "restart", "esc", "back"))
	} else {
		b.WriteString("\n" + m.hints("← ↑ → ↓", "move", "esc", "back", "q", "quit"))
	}
	return b.String()
}

const totalSecrets = 2

func (m model) secretsFound() int {
	n := 0
	if m.foundSnake {
		n++
	}
	if m.foundKonami {
		n++
	}
	return n
}

func mark(found bool) string {
	if found {
		return "✓"
	}
	return "·"
}

func (m model) viewSecret() string {
	body := m.styles.body.Render("You entered the Konami code. Nicely done.") + "\n\n"
	body += m.styles.name.Render(fmt.Sprintf("secrets found: %d/%d", m.secretsFound(), totalSecrets)) + "\n"
	body += m.styles.dim.Render(fmt.Sprintf("%s konami   %s snake (type it on the home screen)",
		mark(m.foundKonami), mark(m.foundSnake))) + "\n\n"
	body += m.styles.dim.Render("Curiosity is the best debugger.")
	return m.screen(m.header("✦ secret unlocked ✦", ""), body, m.hints("esc", "back"))
}
