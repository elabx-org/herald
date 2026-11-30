package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/elabx-org/herald/internal/provisioner"
	"github.com/rs/zerolog/log"
)

type provisionRequest struct {
	Vault    string                     `json:"vault"`
	Item     string                     `json:"item"`
	Category string                     `json:"category,omitempty"` // "login", "api_credentials", "secure_note"
	Fields   map[string]provisionField  `json:"fields"`
}

type provisionField struct {
	Value     string `json:"value,omitempty"` // empty = auto-generate
	Concealed bool   `json:"concealed,omitempty"`
	Overwrite bool   `json:"overwrite,omitempty"` // replace an existing field's value (needs a value)
}

type provisionResponse struct {
	VaultID string            `json:"vault_id"`
	ItemID  string            `json:"item_id"`
	Refs    map[string]string `json:"refs"`
}

func (s *Server) handleProvision(w http.ResponseWriter, r *http.Request) {
	var req provisionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.Vault == "" {
		http.Error(w, "vault is required", http.StatusBadRequest)
		return
	}
	if req.Item == "" {
		http.Error(w, "item is required", http.StatusBadRequest)
		return
	}
	if len(req.Fields) == 0 {
		http.Error(w, "at least one field is required", http.StatusBadRequest)
		return
	}

	if key := keyFrom(r); !key.admin {
		for name := range req.Fields {
			if !key.AllowsRef(req.Vault, req.Item, name) {
				s.refuse(w, key, "provision", "", "this key can't write op://"+req.Vault+"/"+req.Item+"/"+name)
				return
			}
		}
	}

	p := s.prov
	if p == nil {
		http.Error(w, "provisioning unavailable: OP_PROVISION_TOKEN not configured", http.StatusServiceUnavailable)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	specs := make(map[string]provisioner.FieldSpec, len(req.Fields))
	for name, f := range req.Fields {
		specs[name] = provisioner.FieldSpec{
			Value:     f.Value,
			Concealed: f.Concealed,
			Overwrite: f.Overwrite,
		}
	}

	result, err := p.Provision(ctx, provisioner.ProvisionRequest{
		Vault:    req.Vault,
		Item:     req.Item,
		Category: req.Category,
		Fields:   specs,
	})
	if err != nil {
		log.Error().Err(err).Str("vault", req.Vault).Str("item", req.Item).Msg("provision: failed")
		http.Error(w, "provision failed: "+err.Error(), http.StatusInternalServerError)
		return
	}

	log.Info().
		Str("vault", req.Vault).
		Str("item", req.Item).
		Str("item_id", result.ItemID).
		Int("fields", len(result.Refs)).
		Msg("provision: item created")

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(provisionResponse{
		VaultID: result.VaultID,
		ItemID:  result.ItemID,
		Refs:    result.Refs,
	})
}
