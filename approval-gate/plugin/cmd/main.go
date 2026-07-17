package main

import (
	"fmt"

	argocd "github.com/argoproj-labs/argocd-ephemeral-access/api/argoproj/v1alpha1"
	api "github.com/argoproj-labs/argocd-ephemeral-access/api/ephemeral-access/v1alpha1"
	"github.com/hashicorp/go-hclog"
	goPlugin "github.com/hashicorp/go-plugin"

	"github.com/argoproj-labs/argocd-ephemeral-access/pkg/log"
	"github.com/argoproj-labs/argocd-ephemeral-access/pkg/plugin"
)

const (
	annotationApprovedBy = "jit-approval.io/approved-by"
	annotationDeniedBy   = "jit-approval.io/denied-by"
)

// ApprovalPlugin gates GrantAccess until an SRE-admin records approval
// via the approval-gate API (annotation on the AccessRequest).
type ApprovalPlugin struct {
	Logger hclog.Logger
}

func (p *ApprovalPlugin) Init() error {
	p.Logger.Info("approval-gate plugin initialized")
	return nil
}

func (p *ApprovalPlugin) GrantAccess(ar *api.AccessRequest, app *argocd.Application) (*plugin.GrantResponse, error) {
	anns := ar.GetAnnotations()
	if anns == nil {
		anns = map[string]string{}
	}

	if deniedBy, ok := anns[annotationDeniedBy]; ok && deniedBy != "" {
		msg := fmt.Sprintf("Access denied by **%s** via approval-gate.", deniedBy)
		p.Logger.Info("grant denied", "accessRequest", ar.GetName(), "deniedBy", deniedBy)
		return &plugin.GrantResponse{
			Status:  plugin.GrantStatusDenied,
			Message: msg,
		}, nil
	}

	if approvedBy, ok := anns[annotationApprovedBy]; ok && approvedBy != "" {
		msg := fmt.Sprintf("Access approved by **%s** via approval-gate.", approvedBy)
		p.Logger.Info("grant approved", "accessRequest", ar.GetName(), "approvedBy", approvedBy, "app", app.GetName())
		return &plugin.GrantResponse{
			Status:  plugin.GrantStatusGranted,
			Message: msg,
		}, nil
	}

	p.Logger.Info("grant pending SRE-admin approval", "accessRequest", ar.GetName(), "app", app.GetName())
	return &plugin.GrantResponse{
		Status:  plugin.GrantStatusPending,
		Message: "Awaiting approval from **argocdaz-am-sre-admin** in the approval-gate extension.",
	}, nil
}

func (p *ApprovalPlugin) RevokeAccess(ar *api.AccessRequest, app *argocd.Application) (*plugin.RevokeResponse, error) {
	p.Logger.Info("revoke access", "accessRequest", ar.GetName(), "app", app.GetName())
	return &plugin.RevokeResponse{
		Status:  plugin.RevokeStatusRevoked,
		Message: "Ephemeral access revoked (TTL expired or revoked).",
	}, nil
}

func main() {
	zapLogger, err := log.NewZapLogger()
	if err != nil {
		panic(fmt.Sprintf("Error creating zap logger: %s", err))
	}
	logger, err := log.NewPluginLogger(zapLogger)
	if err != nil {
		panic(fmt.Sprintf("Error creating plugin logger: %s", err))
	}

	p := &ApprovalPlugin{Logger: logger}
	srvConfig := plugin.NewServerConfig(p, logger)
	goPlugin.Serve(srvConfig)
}
