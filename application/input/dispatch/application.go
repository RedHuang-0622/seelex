// Package dispatch owns the application-side routing of slash-sigil input.
package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// ToolDeps supplies explicit tool invocation without exposing the host Service.
type ToolDeps struct {
	SessionIDFromContext func(context.Context) string
	CurrentSessionID     func() string
	BindSession          func(context.Context, string) context.Context
	VisibleTools         func(context.Context) []model.Tool
	Executor             any
	Dispatch             func(context.Context, string, string, string) (string, error)
	Persist              func(string) error
}

// ToolExecutor is the Runtime capability used for an admitted tool command.
type ToolExecutor interface {
	DispatchVisibleTool(context.Context, string, string, string) (string, error)
}

// Deps supplies the three slash destinations and their host effects.
type Deps struct {
	Skill           func(string) (model.SkillInfo, bool)
	Command         func(string) (contract.Command, bool)
	ActivateSkill   func(context.Context, model.SkillInfo, []string) error
	EndSkill        func() error
	SkillHint       func(string) string
	Notice          func(string)
	OpenInteraction func(*model.Interaction)
	PublishExit     func()
	Tool            ToolDeps
}

// Application routes one slash-sigil input to Skill, command or a real tool.
type Application struct {
	deps Deps
}

// New constructs the slash-input dispatcher.
func New(deps Deps) *Application {
	return &Application{deps: deps}
}

// Dispatch strips the slash and routes Skill recall without forwarding the
// slash text as ordinary chat input.
func (application *Application) Dispatch(ctx context.Context, input string) error {
	body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(input), "/"))
	if body == "" {
		return nil
	}
	name, rawArgs := split(body)
	args := strings.Fields(rawArgs)
	if application.deps.Skill != nil {
		if skill, ok := application.deps.Skill(name); ok {
			if application.deps.ActivateSkill == nil {
				return fmt.Errorf("skill %q: activation is not wired", name)
			}
			return application.deps.ActivateSkill(ctx, skill, args)
		}
	}
	if application.deps.Command != nil {
		if command, ok := application.deps.Command(name); ok {
			return application.runCommand(ctx, command, args)
		}
	}
	return application.runTool(ctx, name, rawArgs)
}

// DispatchSkill handles dollar-sigil Skill recall.
func (application *Application) DispatchSkill(ctx context.Context, name string, args []string, _ string) error {
	if name == "" {
		return nil
	}
	if name == "end" {
		if application.deps.EndSkill == nil {
			return fmt.Errorf("skill end: handler is not wired")
		}
		return application.deps.EndSkill()
	}
	skill, ok := application.deps.Skill(name)
	if !ok {
		notice := "未知 Skill: " + name
		if application.deps.SkillHint != nil {
			notice += application.deps.SkillHint(name)
		}
		application.notice(notice)
		return fmt.Errorf("%s", notice)
	}
	if application.deps.ActivateSkill == nil {
		return fmt.Errorf("skill %q: activation is not wired", name)
	}
	return application.deps.ActivateSkill(ctx, skill, args)
}

func split(body string) (name, args string) {
	index := strings.IndexAny(body, " \t\r\n")
	if index < 0 {
		return body, ""
	}
	return body[:index], strings.TrimSpace(body[index+1:])
}

func (application *Application) runCommand(ctx context.Context, command contract.Command, args []string) error {
	result, err := command.Execute(ctx, args)
	if err != nil {
		application.notice(err.Error())
		return err
	}
	application.notice(result.Notice)
	if result.Interaction != nil {
		if len(result.Interaction.Options) == 0 {
			application.notice("暂无可选项")
		} else if application.deps.OpenInteraction != nil {
			application.deps.OpenInteraction(result.Interaction)
		}
	}
	if result.Exit && application.deps.PublishExit != nil {
		application.deps.PublishExit()
	}
	return nil
}

func (application *Application) runTool(ctx context.Context, name, rawArgs string) error {
	sessionID := ""
	if application.deps.Tool.SessionIDFromContext != nil {
		sessionID = strings.TrimSpace(application.deps.Tool.SessionIDFromContext(ctx))
	}
	if sessionID == "" && application.deps.Tool.CurrentSessionID != nil {
		sessionID = strings.TrimSpace(application.deps.Tool.CurrentSessionID())
	}
	if sessionID == "" {
		return fmt.Errorf("tool %q: no session is available", name)
	}
	if application.deps.Tool.BindSession != nil {
		ctx = application.deps.Tool.BindSession(ctx, sessionID)
	}
	visible := false
	if application.deps.Tool.VisibleTools != nil {
		for _, tool := range application.deps.Tool.VisibleTools(ctx) {
			if tool.Name == name {
				visible = true
				break
			}
		}
	}
	if !visible {
		return fmt.Errorf("tool %q is not registered or visible for session %q", name, sessionID)
	}
	argsJSON := strings.TrimSpace(rawArgs)
	if argsJSON == "" {
		argsJSON = "{}"
	}
	if !json.Valid([]byte(argsJSON)) {
		return fmt.Errorf("tool %q arguments must be valid JSON", name)
	}
	dispatch := application.deps.Tool.Dispatch
	if dispatch == nil {
		if executor, ok := application.deps.Tool.Executor.(ToolExecutor); ok {
			dispatch = executor.DispatchVisibleTool
		}
	}
	if dispatch == nil {
		return fmt.Errorf("tool %q: direct tool execution is not wired", name)
	}
	_, dispatchErr := dispatch(ctx, sessionID, name, argsJSON)
	if application.deps.Tool.Persist != nil {
		if persistErr := application.deps.Tool.Persist(sessionID); persistErr != nil {
			if dispatchErr != nil {
				return fmt.Errorf("tool %q failed: %w; persist tool result: %v", name, dispatchErr, persistErr)
			}
			return fmt.Errorf("persist tool command session %q: %w", sessionID, persistErr)
		}
	}
	if dispatchErr != nil {
		return fmt.Errorf("tool %q failed: %w", name, dispatchErr)
	}
	return nil
}

func (application *Application) notice(message string) {
	if message != "" && application.deps.Notice != nil {
		application.deps.Notice(message)
	}
}
