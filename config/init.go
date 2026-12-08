package config

import (
	"errors"
	"sync"

	"github.com/docker/docker/client"
)

var (
	once   sync.Once
	cli    *client.Client
	dcrErr error
	mu     sync.Mutex
)

func getClient() (*client.Client, error) {
	c, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, err
	}
	return c, nil
}

func InitiateClientSet() error {
	once.Do(func() {
		cli, dcrErr = getClient()
	})
	if dcrErr != nil {
		return dcrErr
	}
	return nil
}

// DockerClient returns the Docker client. It may be nil if Docker is unavailable
// at startup or on this machine.
func DockerClient() *client.Client {
	mu.Lock()
	defer mu.Unlock()
	return cli
}

// EnsureDockerClient lazily (re)initializes the Docker client. This lets the
// agent start before Docker is installed/ready and recover once it becomes available.
func EnsureDockerClient() (*client.Client, error) {
	mu.Lock()
	if cli != nil {
		c := cli
		mu.Unlock()
		return c, nil
	}
	mu.Unlock()

	c, err := getClient()
	if err != nil {
		return nil, err
	}

	mu.Lock()
	if cli == nil {
		cli = c
		dcrErr = nil
	}
	out := cli
	mu.Unlock()
	if out == nil {
		return nil, errors.New("docker client unavailable")
	}
	return out, nil
}
