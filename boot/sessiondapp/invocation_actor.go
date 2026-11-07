package sessiondapp

import (
	"context"
	"strings"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type invocationActorKey struct{}

func withInvocationActor(ctx context.Context, actor *contracthub.HostInvokeActor) context.Context {
	if ctx == nil || actor == nil {
		return ctx
	}
	identity := contracthub.HostInvokeActor{
		DriverID:   strings.TrimSpace(actor.DriverID),
		DriverKind: strings.TrimSpace(actor.DriverKind),
	}
	if identity.DriverID == "" && identity.DriverKind == "" {
		return ctx
	}
	return context.WithValue(ctx, invocationActorKey{}, identity)
}

// InvocationActor returns the hub-injected caller identity for audit facts.
func InvocationActor(ctx context.Context) contracthub.HostInvokeActor {
	if ctx == nil {
		return contracthub.HostInvokeActor{}
	}
	actor, _ := ctx.Value(invocationActorKey{}).(contracthub.HostInvokeActor)
	return actor
}
