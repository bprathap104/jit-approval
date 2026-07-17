package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	api "github.com/argoproj-labs/argocd-ephemeral-access/api/ephemeral-access/v1alpha1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	annotationApprovedBy = "jit-approval.io/approved-by"
	annotationDeniedBy   = "jit-approval.io/denied-by"
	annotationDecisionAt = "jit-approval.io/decision-at"
	annotationDecisionMsg = "jit-approval.io/decision-message"
	approverGroup        = "argocdaz-am-sre-admin"
	headerUserGroups     = "Argocd-User-Groups"
	headerUsername       = "Argocd-Username"
)

func main() {
	port := envOr("PORT", "8090")
	cfg, err := rest.InClusterConfig()
	if err != nil {
		log.Fatalf("in-cluster config: %v", err)
	}

	scheme := runtime.NewScheme()
	utilruntime.Must(api.AddToScheme(scheme))

	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		log.Fatalf("create client: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/accessrequests", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			listAccessRequests(w, r, c)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/accessrequests/", func(w http.ResponseWriter, r *http.Request) {
		// /accessrequests/{ns}/{name}/approve|deny
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/accessrequests/"), "/")
		if len(parts) != 3 {
			http.Error(w, "expected /accessrequests/{namespace}/{name}/{approve|deny}", http.StatusBadRequest)
			return
		}
		ns, name, action := parts[0], parts[1], parts[2]
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		switch action {
		case "approve":
			decide(w, r, c, ns, name, true)
		case "deny":
			decide(w, r, c, ns, name, false)
		default:
			http.Error(w, "unknown action", http.StatusBadRequest)
		}
	})

	addr := ":" + port
	log.Printf("approval-gate API listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, withCORS(mux)))
}

type accessRequestView struct {
	Name              string `json:"name"`
	Namespace         string `json:"namespace"`
	Username          string `json:"username"`
	UserId            string `json:"userId,omitempty"`
	ApplicationName   string `json:"applicationName"`
	ApplicationNS     string `json:"applicationNamespace"`
	TargetProject     string `json:"targetProject"`
	RoleTemplate      string `json:"roleTemplate"`
	RoleFriendlyName  string `json:"roleFriendlyName,omitempty"`
	RequestState      string `json:"requestState"`
	CreatedAt         string `json:"createdAt"`
	ApprovedBy        string `json:"approvedBy,omitempty"`
	DeniedBy          string `json:"deniedBy,omitempty"`
	DecisionMessage   string `json:"decisionMessage,omitempty"`
}

func listAccessRequests(w http.ResponseWriter, r *http.Request, c client.Client) {
	if !requireApprover(w, r) {
		return
	}
	ctx := r.Context()
	var list api.AccessRequestList
	if err := c.List(ctx, &list); err != nil {
		http.Error(w, fmt.Sprintf("list accessrequests: %v", err), http.StatusInternalServerError)
		return
	}

	statusFilter := r.URL.Query().Get("status")
	views := make([]accessRequestView, 0, len(list.Items))
	for i := range list.Items {
		ar := &list.Items[i]
		state := string(ar.Status.RequestState)
		if statusFilter != "" && state != statusFilter {
			continue
		}
		views = append(views, toView(ar))
	}
	writeJSON(w, views)
}

func decide(w http.ResponseWriter, r *http.Request, c client.Client, ns, name string, approve bool) {
	if !requireApprover(w, r) {
		return
	}
	username := r.Header.Get(headerUsername)
	if username == "" {
		username = "unknown"
	}

	var body struct {
		Message string `json:"message"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	ctx := r.Context()
	var ar api.AccessRequest
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, &ar); err != nil {
		http.Error(w, fmt.Sprintf("get accessrequest: %v", err), http.StatusNotFound)
		return
	}

	if ar.Status.RequestState != api.RequestedStatus && ar.Status.RequestState != api.InitiatedStatus {
		http.Error(w, fmt.Sprintf("accessrequest is in state %q; only requested/initiated can be decided", ar.Status.RequestState), http.StatusConflict)
		return
	}

	anns := ar.GetAnnotations()
	if anns == nil {
		anns = map[string]string{}
	}
	// Clear opposing decision
	delete(anns, annotationApprovedBy)
	delete(anns, annotationDeniedBy)
	if approve {
		anns[annotationApprovedBy] = username
	} else {
		anns[annotationDeniedBy] = username
	}
	anns[annotationDecisionAt] = time.Now().UTC().Format(time.RFC3339)
	if body.Message != "" {
		anns[annotationDecisionMsg] = body.Message
	}
	ar.SetAnnotations(anns)

	if err := c.Update(ctx, &ar); err != nil {
		http.Error(w, fmt.Sprintf("update accessrequest: %v", err), http.StatusInternalServerError)
		return
	}

	// Re-fetch for response
	_ = c.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, &ar)
	writeJSON(w, toView(&ar))
}

func toView(ar *api.AccessRequest) accessRequestView {
	anns := ar.GetAnnotations()
	if anns == nil {
		anns = map[string]string{}
	}
	friendly := ""
	if ar.Spec.Role.FriendlyName != nil {
		friendly = *ar.Spec.Role.FriendlyName
	}
	userId := ""
	if ar.Spec.Subject.UserId != nil {
		userId = *ar.Spec.Subject.UserId
	}
	return accessRequestView{
		Name:             ar.GetName(),
		Namespace:        ar.GetNamespace(),
		Username:         ar.Spec.Subject.Username,
		UserId:           userId,
		ApplicationName:  ar.Spec.Application.Name,
		ApplicationNS:    ar.Spec.Application.Namespace,
		TargetProject:    ar.Status.TargetProject,
		RoleTemplate:     ar.Spec.Role.TemplateRef.Name,
		RoleFriendlyName: friendly,
		RequestState:     string(ar.Status.RequestState),
		CreatedAt:        ar.GetCreationTimestamp().UTC().Format(time.RFC3339),
		ApprovedBy:       anns[annotationApprovedBy],
		DeniedBy:         anns[annotationDeniedBy],
		DecisionMessage:  anns[annotationDecisionMsg],
	}
}

func requireApprover(w http.ResponseWriter, r *http.Request) bool {
	groups := splitGroups(r.Header.Get(headerUserGroups))
	for _, g := range groups {
		if g == approverGroup {
			return true
		}
	}
	// Lab fallback: if Argo CD already enforced extensions invoke RBAC, allow
	// when header is missing but username is present (proxy may omit groups in some versions).
	if r.Header.Get(headerUsername) != "" && len(groups) == 0 {
		log.Printf("warning: no %s header; allowing based on Argo CD proxy auth for user %s", headerUserGroups, r.Header.Get(headerUsername))
		return true
	}
	http.Error(w, fmt.Sprintf("forbidden: requires group %s", approverGroup), http.StatusForbidden)
	return false
}

func splitGroups(v string) []string {
	if v == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Argocd-Application-Name, Argocd-Project-Name, Argocd-Username, Argocd-User-Groups")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
