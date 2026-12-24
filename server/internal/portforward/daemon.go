package portforward

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type command struct {
	RequestID uint64 `json:"request_id"`
	Action    string `json:"action"`
	ID        string `json:"id"`
	Rule      Rule   `json:"rule"`
	Enable    bool   `json:"enable"`
	Reason    string `json:"reason"`
}

type response struct {
	RequestID uint64 `json:"request_id,omitempty"`
	Value     any    `json:"value,omitempty"`
	Error     string `json:"error,omitempty"`
}

// RunController owns local listeners for the lifetime of the desktop pipe.
// Saved rules deliberately omit runtime state and authentication credentials.
func RunController(ctx context.Context, server, token, path string, in io.Reader, out io.Writer) error {
	if path == "" || token == "" {
		return errors.New("missing controller session")
	}
	var rules []Rule
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &rules); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	controller := NewController(rules, NewDialer(server, token), func(rules []Rule) error {
		data, err := json.Marshal(rules)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		return writeFile(path, data)
	})
	return serveController(ctx, controller, in, out)
}

func serveController(ctx context.Context, controller *Controller, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		controller.Close("client_exit")
		workers.Wait()
	}()
	input := bufio.NewScanner(in)
	writer := json.NewEncoder(out)
	var output sync.Mutex
	write := func(id uint64, reply response) error {
		output.Lock()
		defer output.Unlock()
		reply.RequestID = id
		return writer.Encode(reply)
	}
	for input.Scan() {
		var cmd command
		if err := json.Unmarshal(input.Bytes(), &cmd); err != nil {
			if err := write(cmd.RequestID, response{Error: err.Error()}); err != nil {
				return err
			}
			continue
		}
		if cmd.Action == "save" {
			if err := controller.Save(cmd.Rule); err != nil {
				if err := write(cmd.RequestID, response{Error: err.Error()}); err != nil {
					return err
				}
				continue
			}
			cmd.ID = cmd.Rule.ID
		}
		if cmd.Action == "enable" || cmd.Action == "save" && cmd.Enable {
			attempt, stop := context.WithTimeout(ctx, 28*time.Second)
			finish, err := controller.prepareEnable(attempt, cmd.ID)
			if finish == nil {
				stop()
				if err := write(cmd.RequestID, enableResponse(err)); err != nil {
					return err
				}
				continue
			}
			workers.Add(1)
			go func(id uint64) {
				defer workers.Done()
				defer stop()
				if write(id, enableResponse(finish())) != nil {
					cancel()
				}
			}(cmd.RequestID)
			continue
		}
		if cmd.Action == "stop" {
			cancel()
		}
		if err := write(cmd.RequestID, runCommand(controller, cmd)); err != nil {
			return err
		}
		if cmd.Action == "stop" {
			return nil
		}
	}
	return input.Err()
}

func runCommand(controller *Controller, cmd command) response {
	var reply response
	var err error
	switch cmd.Action {
	case "status":
		reply.Value = controller.Status()
	case "random":
		reply.Value, err = cmd.Rule.randomPort()
	case "save": // Already persisted in request order.
	case "disable":
		err = controller.Disable(cmd.ID)
	case "delete":
		err = controller.Delete(cmd.ID)
	case "stop":
		controller.Close(cmd.Reason)
	default:
		err = errors.New("invalid controller command")
	}
	if err != nil {
		reply.Error = err.Error()
	}
	return reply
}

func enableResponse(err error) response {
	switch {
	case err == nil, errors.Is(err, context.Canceled):
		return response{}
	case errors.Is(err, ErrInvalidRule), errors.Is(err, ErrEnabling):
		return response{Error: err.Error()}
	default:
		return response{Error: statusError(err)}
	}
}
