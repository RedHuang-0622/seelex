package workspaceadapter

import (
	"fmt"

	"github.com/RedHuang-0622/seelex/middle/protocol/model"
	"github.com/RedHuang-0622/seelex/store/workspace"
)

func (port Port) WorkspaceEnvironments(id string) ([]model.WorkspaceEnvironmentInfo, string, error) {
	if port.Repo == nil {
		return nil, "", fmt.Errorf("workspace environments: repo is not assembled")
	}
	list, defaultEnv, err := port.Repo.Environments(id)
	if err != nil {
		return nil, "", err
	}
	out := make([]model.WorkspaceEnvironmentInfo, 0, len(list))
	for _, item := range list {
		out = append(out, adaptEnvironment(id, item))
	}
	return out, defaultEnv, nil
}

func (port Port) SetWorkspaceEnvironment(id, name string, change model.WorkspaceEnvironmentChange) (model.WorkspaceEnvironmentInfo, error) {
	if port.Repo == nil {
		return model.WorkspaceEnvironmentInfo{}, fmt.Errorf("workspace environments: repo is not assembled")
	}
	if change.Delete {
		if err := port.Repo.DeleteEnvironment(id, name); err != nil {
			return model.WorkspaceEnvironmentInfo{}, err
		}
		return model.WorkspaceEnvironmentInfo{WorkspaceID: id, Name: name}, nil
	}
	info, err := port.Repo.SetEnvironment(id, name, workspace.Environment{
		SSHEndpoint: workspace.SSHEndpoint{
			Host: change.Host, Port: change.Port, User: change.User, RemoteRoot: change.RemoteRoot,
		},
		Note: change.Note,
	}, change.Password)
	if err != nil {
		return model.WorkspaceEnvironmentInfo{}, err
	}
	if change.MakeDefault {
		if err := port.Repo.SetDefaultEnvironment(id, name); err != nil {
			return model.WorkspaceEnvironmentInfo{}, err
		}
		list, defaultEnv, listErr := port.Repo.Environments(id)
		if listErr != nil {
			return model.WorkspaceEnvironmentInfo{}, listErr
		}
		for _, item := range list {
			if item.Name == name {
				adapted := adaptEnvironment(id, item)
				adapted.Default = item.Name == defaultEnv
				return adapted, nil
			}
		}
	}
	return adaptEnvironment(id, info), nil
}

func (port Port) DeleteWorkspaceEnvironment(id, name string) error {
	if port.Repo == nil {
		return fmt.Errorf("workspace environments: repo is not assembled")
	}
	return port.Repo.DeleteEnvironment(id, name)
}

func (port Port) SetDefaultWorkspaceEnvironment(id, name string) error {
	if port.Repo == nil {
		return fmt.Errorf("workspace environments: repo is not assembled")
	}
	return port.Repo.SetDefaultEnvironment(id, name)
}

func adaptEnvironment(workspaceID string, item workspace.EnvironmentInfo) model.WorkspaceEnvironmentInfo {
	return model.WorkspaceEnvironmentInfo{
		WorkspaceID: workspaceID,
		Name:        item.Name,
		Host:        item.Host,
		Port:        item.Port,
		User:        item.User,
		RemoteRoot:  item.RemoteRoot,
		Note:        item.Note,
		PasswordSet: item.PasswordSet,
		Default:     item.Default,
	}
}
