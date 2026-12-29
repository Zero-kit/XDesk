package portforward

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type command struct {
	RequestID uint64               `json:"request_id"`
	Action    string               `json:"action"`
	ID        string               `json:"id"`
	Rule      Rule                 `json:"rule"`
	Enable    bool                 `json:"enable"`
	Reason    string               `json:"reason"`
	Revision  *int64               `json:"revision"`
	Rules     []Rule               `json:"rules"`
	Options   *localForwardOptions `json:"options"`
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
	controller := NewController(nil, NewDialer(server, token, func(device string) string {
		// Re-read the local key on each dial. Pairings are never part of synced rules.
		b, err := os.ReadFile(filepath.Join(path+".pairs", fmt.Sprintf("%x", sha256.Sum256([]byte(device)))))
		if err != nil {
			return ""
		}
		return string(b)
	}), func([]Rule) error { return ErrInvalidRule })
	local, err := openLocalTemplates(path+".runtime", controller)
	if err != nil {
		return err
	}
	return serveController(ctx, controller, local, in, out)
}

func serveController(ctx context.Context, controller *Controller, local *localTemplates, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		controller.Close("client_exit")
		workers.Wait()
	}()
	input := bufio.NewScanner(in)
	input.Buffer(make([]byte, 4096), 512<<10)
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
		if local != nil {
			reply, handled := localCommand(local, cmd)
			if handled {
				if err := write(cmd.RequestID, reply); err != nil {
					return err
				}
				continue
			}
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

func localCommand(local *localTemplates, cmd command) (response, bool) {
	var reply response
	var err error
	switch cmd.Action {
	case "status":
		reply.Value = local.status()
	case "reconcile":
		if cmd.Revision == nil || cmd.Rules == nil {
			err = ErrInvalidRule
		} else {
			err = local.apply(*cmd.Revision, cmd.Rules)
		}
	case "configure_runtime":
		if cmd.Options == nil {
			err = ErrInvalidRule
		} else if cmd.Revision == nil || *cmd.Revision != local.revision {
			err = ErrTemplateChanged
		} else {
			err = local.configure(cmd.ID, *cmd.Options)
		}
	case "enable":
		if cmd.Revision != nil && *cmd.Revision == local.revision && local.revision >= 0 {
			return response{}, false
		}
		err = ErrTemplateChanged
	case "save", "delete":
		err = ErrInvalidRule
	default:
		return response{}, false
	}
	if err != nil {
		reply.Error = err.Error()
	}
	return reply, true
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
	case "reconcile":
		if cmd.Revision == nil || cmd.Rules == nil {
			err = ErrInvalidRule
		} else {
			err = controller.ReconcileTemplates(*cmd.Revision, cmd.Rules)
		}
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
