package main

import (
	"embed"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/lipgloss"
)

//go:embed notif.mp3 break.mp3
var audioFiles embed.FS

// Model represents the application state
type model struct {
	mode       Mode          // Current mode (Work or Break)
	duration   time.Duration // Total duration of current phase
	elapsed    time.Duration // Time elapsed in current phase
	progress   progress.Model // Progress bar component
	quitting   bool          // Whether user is quitting
	lastTick   time.Time     // Last time we received a tick
	audioReady bool          // Whether audio system is ready
	audioError string        // Audio initialization error message
}

// Mode represents the current timer mode
type Mode int

const (
	WorkMode Mode = iota
	BreakMode
)

func (m Mode) String() string {
	switch m {
	case WorkMode:
		return "WORK"
	case BreakMode:
		return "BREAK"
	default:
		return "UNKNOWN"
	}
}

// Messages
type (
	tickMsg       time.Time
	modeChangeMsg Mode
	audioReadyMsg struct{}
	audioErrorMsg string
)

// Styles
var (
	statusStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("205")).
			Bold(true).
			Padding(0, 2)

	timerStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("230")).
			Bold(true).
			Width(10).
			Align(lipgloss.Center)

	helpStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("241")).
			Padding(1, 0)

	errorStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("203")).
			Padding(0, 1)

	successStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("86")).
			Padding(0, 1)
)

func initialModel(workDuration, breakDuration time.Duration) model {
	p := progress.New(
		progress.WithDefaultGradient(),
		progress.WithWidth(40),
		progress.WithoutPercentage(),
	)
	return model{
		mode:     WorkMode,
		duration: workDuration,
		elapsed:  0,
		progress: p,
		lastTick: time.Now(),
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(
		tickCmd(),
		checkAudioCmd(),
	)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		}

	case tickMsg:
		now := time.Time(msg)
		delta := now.Sub(m.lastTick)
		m.lastTick = now
		m.elapsed += delta

		// Check if phase is complete
		if m.elapsed >= m.duration {
			// Determine which sound to play based on transition
			var soundFile string
			if m.mode == WorkMode {
				// Work -> Break: use notif.mp3
				soundFile = "notif.mp3"
			} else {
				// Break -> Work: use break.mp3
				soundFile = "break.mp3"
			}

			// Play notification sound
			cmd := playNotificationCmd(soundFile)

			// Switch modes
			var newMode Mode
			var newDuration time.Duration
			if m.mode == WorkMode {
				newMode = BreakMode
				newDuration = breakDuration
			} else {
				newMode = WorkMode
				newDuration = workDuration
			}

			m.mode = newMode
			m.duration = newDuration
			m.elapsed = 0
			m.progress = progress.New(
				progress.WithDefaultGradient(),
				progress.WithWidth(40),
				progress.WithoutPercentage(),
			)

			return m, tea.Batch(cmd, tickCmd())
		}

		// Update progress bar
		ratio := float64(m.elapsed) / float64(m.duration)
		if ratio > 1.0 {
			ratio = 1.0
		}

		var cmd tea.Cmd
		progressModel, cmd := m.progress.Update(ratio)
		m.progress = progressModel.(progress.Model)
		return m, tea.Batch(cmd, tickCmd())

	case audioReadyMsg:
		m.audioReady = true
		return m, nil

	case audioErrorMsg:
		m.audioError = string(msg)
		return m, nil
	}

	return m, nil
}

func (m model) View() string {
	if m.quitting {
		return "Thanks for using Sehat! Stay healthy!\n"
	}

	// Calculate remaining time
	remaining := m.duration - m.elapsed
	if remaining < 0 {
		remaining = 0
	}

	minutes := int(remaining.Minutes())
	seconds := int(remaining.Seconds()) % 60

	// Build the UI
	var title string

	if m.mode == WorkMode {
		title = "WORK MODE"
	} else {
		title = "BREAK MODE"
	}

	// Status indicator
	statusText := statusStyle.Width(20).Align(lipgloss.Center).Render(title)

	// Timer
	timerText := timerStyle.Render(fmt.Sprintf("%02d:%02d", minutes, seconds))

	// Progress bar
	ratio := float64(m.elapsed) / float64(m.duration)
	if ratio > 1.0 {
		ratio = 1.0
	}

	// Create gradient based on mode
	var progressOpts []progress.Option
	progressOpts = append(progressOpts,
		progress.WithWidth(40),
		progress.WithoutPercentage(),
	)

	if m.mode == WorkMode {
		progressOpts = append(progressOpts, progress.WithGradient("#FF5F87", "#BD93F9"))
	} else {
		progressOpts = append(progressOpts, progress.WithGradient("#50FA7B", "#8BE9FD"))
	}

	p := progress.New(progressOpts...)
	bar := p.ViewAs(ratio)

	// Help text
	helpText := helpStyle.Render("Press 'q' to quit")

	// Audio status
	audioStatus := ""
	if m.audioError != "" {
		audioStatus = errorStyle.Render("⚠ Audio unavailable: " + m.audioError)
	} else if m.audioReady {
		audioStatus = successStyle.Render("✓ Audio ready")
	}

	// Combine everything
	content := lipgloss.JoinVertical(lipgloss.Center,
		"",
		statusText,
		"",
		timerText,
		"",
		bar,
		"",
		helpText,
	)

	if audioStatus != "" {
		content = lipgloss.JoinVertical(lipgloss.Center,
			content,
			"",
			audioStatus,
		)
	}

	return content + "\n"
}

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func checkAudioCmd() tea.Cmd {
	return func() tea.Msg {
		// Check if audio player is available
		cmd := getAudioPlayerCommand()
		if cmd == "" {
			return audioErrorMsg("no audio player found")
		}
		return audioReadyMsg{}
	}
}

func playNotificationCmd(soundFile string) tea.Cmd {
	return func() tea.Msg {
		// Play audio in a goroutine to avoid blocking the UI
		go func() {
			err := playSound(soundFile)
			if err != nil {
				log.Printf("Error playing sound: %v\n", err)
			}
		}()
		return nil
	}
}

// getAudioPlayerCommand returns the appropriate audio player command for the platform
func getAudioPlayerCommand() string {
	switch runtime.GOOS {
	case "darwin":
		// Check for afplay (built-in on macOS)
		if _, err := exec.LookPath("afplay"); err == nil {
			return "afplay"
		}
		// Fallback to other players
		if _, err := exec.LookPath("ffplay"); err == nil {
			return "ffplay"
		}
		if _, err := exec.LookPath("play"); err == nil {
			return "play"
		}
	case "linux":
		// Check for common Linux audio players
		players := []string{"aplay", "paplay", "mpg123", "ffplay", "play"}
		for _, player := range players {
			if _, err := exec.LookPath(player); err == nil {
				return player
			}
		}
	case "windows":
		// Windows has built-in media player support
		return "windows"
	}
	return ""
}

// createTempAudioFile creates a temporary file with the embedded audio
func createTempAudioFile(filename string) (string, error) {
	data, err := audioFiles.ReadFile(filename)
	if err != nil {
		return "", fmt.Errorf("failed to read embedded audio: %w", err)
	}

	// Create a temporary file
	tmpFile, err := os.CreateTemp("", "sehat-notif-*.mp3")
	if err != nil {
		return "", fmt.Errorf("failed to create temp file: %w", err)
	}

	// Write the audio data
	if _, err := tmpFile.Write(data); err != nil {
		tmpFile.Close()
		os.Remove(tmpFile.Name())
		return "", fmt.Errorf("failed to write audio data: %w", err)
	}

	// Close the file
	if err := tmpFile.Close(); err != nil {
		os.Remove(tmpFile.Name())
		return "", fmt.Errorf("failed to close temp file: %w", err)
	}

	return tmpFile.Name(), nil
}

func playSound(soundFile string) error {
	player := getAudioPlayerCommand()
	if player == "" {
		return fmt.Errorf("no audio player available")
	}

	// Create temporary file with embedded audio
	tmpFile, err := createTempAudioFile(soundFile)
	if err != nil {
		return err
	}
	defer os.Remove(tmpFile)

	// Play the audio using the appropriate command
	switch runtime.GOOS {
	case "darwin":
		// macOS using afplay
		cmd := exec.Command("afplay", tmpFile)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("afplay failed: %w", err)
		}
	case "linux":
		// Linux using aplay, paplay, or other players
		var cmd *exec.Cmd
		switch player {
		case "aplay":
			cmd = exec.Command("aplay", "-q", tmpFile)
		case "paplay":
			cmd = exec.Command("paplay", tmpFile)
		case "mpg123":
			cmd = exec.Command("mpg123", "-q", tmpFile)
		case "ffplay":
			cmd = exec.Command("ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet", tmpFile)
		case "play":
			cmd = exec.Command("play", "-q", tmpFile)
		}
		if cmd != nil {
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("%s failed: %w", player, err)
			}
		}
	case "windows":
		// Windows using PowerShell to play media
		tmpFileAbs, _ := filepath.Abs(tmpFile)
		psCmd := fmt.Sprintf(
			`(New-Object Media.SoundPlayer "%s").PlaySync()`,
			tmpFileAbs,
		)
		cmd := exec.Command("powershell", "-Command", psCmd)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("windows audio failed: %w", err)
		}
	}

	return nil
}

// Global durations that can be set via flags
var (
	workDuration  time.Duration
	breakDuration time.Duration
)

func init() {
	// Set up command-line flags
	flag.DurationVar(&workDuration, "work", 20*time.Minute, "Work duration (e.g., 20m, 30m)")
	flag.DurationVar(&breakDuration, "break", 5*time.Minute, "Break duration (e.g., 5m, 10m)")
}

func main() {
	flag.Parse()

	// Setup signal handling for graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	// Create the program
	p := tea.NewProgram(
		initialModel(workDuration, breakDuration),
		tea.WithAltScreen(),
	)

	// Run in a goroutine to handle signals
	runErr := make(chan error, 1)
	go func() {
		runErr <- p.Start()
	}()

	// Wait for either program completion or signal
	select {
	case <-sigChan:
		// Signal received, program will handle cleanup
		fmt.Println("\nReceived interrupt signal, shutting down...")
		p.Quit()
	case err := <-runErr:
		if err != nil {
			log.Printf("Error running program: %v\n", err)
			os.Exit(1)
		}
	}
}
