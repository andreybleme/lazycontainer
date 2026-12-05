package container

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

type Container struct {
	ID    string
	Name  string // compose service name, or the ID for standalone containers
	State string
	Image string

	// Project and Service come from the docker compose labels; Project is
	// empty for containers that were not started by compose.
	Project string
	Service string
}

// Compose labels set by docker compose / container-compose.
const (
	labelComposeProject = "com.docker.compose.project"
	labelComposeService = "com.docker.compose.service"
)

type ContainerDetails struct {
	Project     string
	Service     string
	ID          string
	Image       string
	CPU         int64
	Memory      int64
	Networks    []string
	Environment []string
}

type NetworkInfo struct {
	Address  string `json:"address"`
	Network  string `json:"network"`
	Hostname string `json:"hostname"`
	Gateway  string `json:"gateway"`
}

type NetworksField []string
type containerInspectRaw struct {
	Configuration struct {
		ID     string            `json:"id"`
		Labels map[string]string `json:"labels"`
		Image  struct {
			Descriptor struct {
				Digest string `json:"digest"`
			} `json:"descriptor"`
			Reference string `json:"reference"`
		} `json:"image"`
		Resources struct {
			CPUs          int64 `json:"cpus"`
			MemoryInBytes int64 `json:"memoryInBytes"`
		} `json:"resources"`
		InitProcess struct {
			Environment []string `json:"environment"`
		} `json:"initProcess"`
		Networks NetworksField `json:"networks"`
	} `json:"configuration"`
	Networks NetworksField `json:"networks"`
}

type listEntryRaw struct {
	Status struct {
		State string `json:"state"`
	} `json:"status"`
	Configuration struct {
		ID     string            `json:"id"`
		Labels map[string]string `json:"labels"`
		Image  struct {
			Reference string `json:"reference"`
		} `json:"image"`
	} `json:"configuration"`
}

// ParseList parses the output of `container list --all --format json`.
func ParseList(data []byte) ([]Container, error) {
	var entries []listEntryRaw
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("failed to parse container list JSON: %w", err)
	}

	containers := make([]Container, 0, len(entries))
	for _, e := range entries {
		c := Container{
			ID:      e.Configuration.ID,
			Name:    e.Configuration.ID,
			State:   e.Status.State,
			Image:   e.Configuration.Image.Reference,
			Project: e.Configuration.Labels[labelComposeProject],
			Service: e.Configuration.Labels[labelComposeService],
		}
		// a service name without a project is not a compose group
		if c.Project != "" && c.Service != "" {
			c.Name = c.Service
		} else {
			c.Project, c.Service = "", ""
		}
		containers = append(containers, c)
	}
	return containers, nil
}

func ListAll() ([]Container, error) {
	output, err := exec.Command("container", "list", "--all", "--format", "json").Output()
	if err != nil {
		return nil, err
	}
	return ParseList(output)
}

func GetDetails(id string) (ContainerDetails, error) {
	rawJSON, err := inspect(id)
	if err != nil {
		return ContainerDetails{}, err
	}

	var entries []containerInspectRaw
	if err := json.Unmarshal([]byte(rawJSON), &entries); err != nil {
		return ContainerDetails{}, fmt.Errorf("failed to parse container JSON: %w", err)
	}
	if len(entries) == 0 {
		return ContainerDetails{}, fmt.Errorf("no container entries found in inspect output")
	}

	e := entries[0]

	// show base configuration.networks if not set in base struct
	networks := e.Networks
	if len(e.Networks) == 0 {
		networks = e.Configuration.Networks
	}

	containerDetails := ContainerDetails{
		Project:     e.Configuration.Labels[labelComposeProject],
		Service:     e.Configuration.Labels[labelComposeService],
		ID:          e.Configuration.ID,
		Image:       e.Configuration.Image.Reference,
		CPU:         e.Configuration.Resources.CPUs,
		Memory:      e.Configuration.Resources.MemoryInBytes,
		Networks:    networks,
		Environment: e.Configuration.InitProcess.Environment,
	}
	return containerDetails, nil
}

// LogTailLines is how many lines from the end of the logs GetLogs fetches.
// Reading everything would be slow and heavy to render for chatty containers.
const LogTailLines = 1000

func GetLogs(id string) (string, error) {
	output, err := exec.Command("container", "logs", "-n", strconv.Itoa(LogTailLines), id).Output()
	if err != nil {
		return "Error reading container logs", err
	}

	return string(output), nil
}

func inspect(id string) (string, error) {
	output, err := exec.Command("container", "inspect", id).Output()
	if err != nil {
		return "Error inspecting container", err
	}

	return string(output), nil
}

func (nf *NetworksField) UnmarshalJSON(data []byte) error {
	var strArr []string
	if err := json.Unmarshal(data, &strArr); err == nil {
		*nf = strArr
		return nil
	}

	var objArr []NetworkInfo
	if err := json.Unmarshal(data, &objArr); err == nil {
		var result []string
		for _, n := range objArr {
			result = append(result, n.Address)
		}
		*nf = result
		return nil
	}

	return fmt.Errorf("networks field is neither []string nor []NetworkInfo")
}

// Start starts a stopped container.
func Start(id string) error { return run("start", id) }

// Stop stops a running container.
func Stop(id string) error { return run("stop", id) }

// Restart stops and starts a container. The CLI has no restart command.
// A failing stop (for example, the container is already stopped) is ignored
// so restart also works as a start.
func Restart(id string) error {
	_ = Stop(id)
	return Start(id)
}

func run(args ...string) error {
	out, err := exec.Command("container", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("container %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Stats is a point-in-time resource usage sample of a running container.
type Stats struct {
	ID               string  `json:"id"`
	CPUUtilization   float64 `json:"cpuUtilization"` // fraction: 0.03 == 3%
	MemoryUsageBytes uint64  `json:"memoryUsageBytes"`
	MemoryLimitBytes uint64  `json:"memoryLimitBytes"`
	NetworkRxBytes   uint64  `json:"networkRxBytes"`
	NetworkTxBytes   uint64  `json:"networkTxBytes"`
	BlockReadBytes   uint64  `json:"blockReadBytes"`
	BlockWriteBytes  uint64  `json:"blockWriteBytes"`
	NumProcesses     int     `json:"numProcesses"`
}

// CPUPercent returns the CPU utilization as a percentage.
func (s Stats) CPUPercent() float64 { return s.CPUUtilization * 100 }

// ErrNotRunning is returned when the CLI has no stats for the container, which
// happens while it is stopped, restarting or still booting (it answers `[]`).
var ErrNotRunning = errors.New("container is not running")

// ParseStats parses the output of `container stats --format json`.
func ParseStats(data []byte) (Stats, error) {
	var entries []Stats
	if err := json.Unmarshal(data, &entries); err != nil {
		return Stats{}, fmt.Errorf("failed to parse stats JSON: %w", err)
	}
	if len(entries) == 0 {
		return Stats{}, ErrNotRunning
	}
	return entries[0], nil
}

// GetStats takes a single stats sample of the container.
func GetStats(id string) (Stats, error) {
	output, err := exec.Command("container", "stats", "--no-stream", "--format", "json", id).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return Stats{}, fmt.Errorf("%s", strings.TrimSpace(string(ee.Stderr)))
		}
		return Stats{}, err
	}
	return ParseStats(output)
}
