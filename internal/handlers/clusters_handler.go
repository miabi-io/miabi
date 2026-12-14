// Copyright (c) 2026 Jonas Kaninda.
//
// This file is part of Miabi.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package handlers

import (
	"context"
	"errors"
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/cluster"
	"github.com/miabi-io/miabi/internal/services/node"
)

// A node that stopped reporting fades out of the cluster's figures.
const clusterUsageMaxAge = 5 * time.Minute

// ConnectivityApplier deploys or tears down a node's gateway after its connectivity changed.
type ConnectivityApplier func(ctx context.Context, prev, srv *models.Server)

// SetConnectivityApplier wires the node gateway lifecycle used by ConvertIngress.
func (h *ClusterHandler) SetConnectivityApplier(fn ConnectivityApplier) { h.applyConnectivity = fn }

// ListClusters returns every cluster, the default first, with its node count.
func (h *ClusterHandler) ListClusters(c *okapi.Context) error {
	list, err := h.cluster.Clusters()
	if err != nil {
		return c.AbortInternalServerError("failed to list clusters", err)
	}
	// One pass over the nodes for the whole list, rather than a query per cluster.
	if h.capacity != nil {
		if byCluster, cerr := h.capacity.SumCapacityByCluster(clusterUsageMaxAge); cerr == nil {
			for i := range list {
				if cap, ok := byCluster[list[i].ID]; ok {
					list[i].Capacity = clusterCapacity(cap)
				}
			}
		}
	}
	return ok(c, list)
}

// Pure read, so the console can describe the change before an admin makes it.
func (h *ClusterHandler) Dedication(c *okapi.Context) error {
	id, err := resolveID(c.Param("clusterID"), h.cluster.ClusterIDByUID)
	if err != nil {
		return c.AbortBadRequest("invalid cluster id")
	}
	impact, err := h.cluster.Dedication(id)
	if err != nil {
		return c.AbortInternalServerError("failed to read the location's tenants", err)
	}
	return ok(c, impact)
}

// GetCluster returns one cluster with its node count.
func (h *ClusterHandler) GetCluster(c *okapi.Context) error {
	id, err := resolveID(c.Param("clusterID"), h.cluster.ClusterIDByUID)
	if err != nil {
		return c.AbortBadRequest("invalid cluster id")
	}
	cl, err := h.cluster.Cluster(id)
	if err != nil {
		return h.mapClusterErr(c, err)
	}
	cl.ExternalApps = h.cluster.ExternalApps(cl.ID)
	if h.capacity != nil {
		if cap, cerr := h.capacity.SumCapacity(cl.ID, clusterUsageMaxAge); cerr == nil {
			cl.Capacity = clusterCapacity(cap)
		}
	}
	return ok(c, cl)
}

// Omitted fields are left unchanged.
type UpdateClusterRequest struct {
	Body UpdateClusterRequestBody `json:"body"`
}

type UpdateClusterRequestBody struct {
	// DisplayName is the location name tenants see, e.g. "Frankfurt". Empty clears it.
	DisplayName *string `json:"display_name"`
	// LocationCode is the short region code, e.g. "eu-central". Empty clears it.
	LocationCode *string `json:"location_code"`
	// Visibility "restricted" hides the location from tenants; only platform admins place into it.
	Visibility string `json:"visibility" enum:"all,restricted,organization"`
	// The owning org is also confined to the clusters it owns; 0 releases the location to shared.
	OrganizationID *uint `json:"organization_id"`
	// Cordoned stops new placements in the location; running workloads stay.
	Cordoned *bool `json:"cordoned"`
	// Empty turns one-click external access off; a change re-hosts the URLs already generated.
	ExternalBaseDomain *string `json:"external_base_domain"`
	// ExternalCertProvider names the gateway's certManager provider for those URLs; empty uses its default.
	ExternalCertProvider *string `json:"external_cert_provider"`
	// Must cover *.<external domain>; 0 goes back to a certificate per app.
	ExternalCertificateID *uint `json:"external_certificate_id"`
	// "dnsrr" is for hosts that cannot run IPVS, such as LXC containers; running services switch in place.
	ServiceEndpointMode string `json:"service_endpoint_mode" enum:"vip,dnsrr"`
	// Each IP gets its own A or AAAA record; the hostname is a CNAME target used only when there is no IP.
	IngressIP       *string `json:"ingress_ip"`
	IngressIPv6     *string `json:"ingress_ipv6"`
	IngressHostname *string `json:"ingress_hostname"`
	// Required whenever organization_id actually changes hands.
	Acknowledge bool `json:"acknowledge"`
}

// UpdateCluster renames a cluster, sets its location code, visibility or cordon.
func (h *ClusterHandler) UpdateCluster(c *okapi.Context, req *UpdateClusterRequest) error {
	id, err := resolveID(c.Param("clusterID"), h.cluster.ClusterIDByUID)
	if err != nil {
		return c.AbortBadRequest("invalid cluster id")
	}
	patch := cluster.ClusterPatch{
		DisplayName:  req.Body.DisplayName,
		LocationCode: req.Body.LocationCode,
		Cordoned:     req.Body.Cordoned,
	}
	if req.Body.Visibility != "" {
		v := models.ClusterVisibility(req.Body.Visibility)
		patch.Visibility = &v
	}
	if req.Body.OrganizationID != nil {
		if *req.Body.OrganizationID != 0 && h.orgs != nil {
			if _, err := h.orgs.Get(*req.Body.OrganizationID); err != nil {
				return c.AbortBadRequest("no such organization")
			}
		}
		if err := h.ee.RequireMutable(enterprise.FlagOrganizations); err != nil {
			return entitlementAbort(c, err)
		}
		patch.OrganizationID = req.Body.OrganizationID
		patch.Acknowledge = req.Body.Acknowledge
	}
	patch.ExternalBaseDomain, patch.ExternalCertProvider = req.Body.ExternalBaseDomain, req.Body.ExternalCertProvider
	patch.ExternalCertificateID = req.Body.ExternalCertificateID
	patch.IngressIP, patch.IngressIPv6, patch.IngressHostname = req.Body.IngressIP, req.Body.IngressIPv6, req.Body.IngressHostname
	if req.Body.ServiceEndpointMode != "" {
		mode := models.ServiceEndpointMode(req.Body.ServiceEndpointMode)
		patch.ServiceEndpointMode = &mode
	}
	cl, err := h.cluster.UpdateCluster(id, patch)
	if err != nil {
		return h.mapClusterErr(c, err)
	}
	cl.ExternalApps = h.cluster.ExternalApps(cl.ID)
	h.record(c, "cluster.update", cl.ID)
	return ok(c, cl)
}

// SetClusterGatewayRequest picks the node serving a swarm cluster's routes.
type SetClusterGatewayRequest struct {
	Body SetClusterGatewayRequestBody `json:"body"`
}

type SetClusterGatewayRequestBody struct {
	// ServerID is an edge-gateway node of the cluster.
	ServerID uint `json:"server_id" required:"true"`
	// Omitted fields keep their value; empty clears one.
	IngressIP       *string `json:"ingress_ip"`
	IngressIPv6     *string `json:"ingress_ipv6"`
	IngressHostname *string `json:"ingress_hostname"`
}

// SetClusterGateway picks the node that serves a swarm cluster's routes and the address its DNS points at.
func (h *ClusterHandler) SetClusterGateway(c *okapi.Context, req *SetClusterGatewayRequest) error {
	id, err := resolveID(c.Param("clusterID"), h.cluster.ClusterIDByUID)
	if err != nil {
		return c.AbortBadRequest("invalid cluster id")
	}
	patch := cluster.GatewayPatch{ServerID: req.Body.ServerID}
	if req.Body.IngressIP != nil || req.Body.IngressIPv6 != nil || req.Body.IngressHostname != nil {
		cur, err := h.cluster.Cluster(id)
		if err != nil {
			return h.mapClusterErr(c, err)
		}
		addr := cur.PublicAddress()
		if req.Body.IngressIP != nil {
			addr.IPv4 = *req.Body.IngressIP
		}
		if req.Body.IngressIPv6 != nil {
			addr.IPv6 = *req.Body.IngressIPv6
		}
		if req.Body.IngressHostname != nil {
			addr.Hostname = *req.Body.IngressHostname
		}
		patch.Address = &addr
	}
	cl, err := h.cluster.SetGateway(c.Request().Context(), id, patch)
	if err != nil {
		return h.mapClusterErr(c, err)
	}
	h.record(c, "cluster.gateway", cl.ID)
	return ok(c, cl)
}

// ConvertIngressRequest settles how a standalone cluster's node serves its apps.
type ConvertIngressRequest struct {
	Body ConvertIngressRequestBody `json:"body"`
}

type ConvertIngressRequestBody struct {
	// "join" joins the node to a swarm cluster as a worker, whose gateway then serves them.
	Action          string `json:"action" required:"true" enum:"gateway,join"`
	TargetClusterID uint   `json:"target_cluster_id"`
}

// ConvertIngress gives a standalone cluster's node a gateway to serve its apps: its own, or a swarm's.
func (h *ClusterHandler) ConvertIngress(c *okapi.Context, req *ConvertIngressRequest) error {
	id, err := resolveID(c.Param("clusterID"), h.cluster.ClusterIDByUID)
	if err != nil {
		return c.AbortBadRequest("invalid cluster id")
	}
	cl, err := h.cluster.Cluster(id)
	if err != nil {
		return h.mapClusterErr(c, err)
	}
	if cl.IsDefault || cl.Mode != models.ClusterModeStandalone {
		return c.AbortBadRequest("only a standalone cluster's node can be converted")
	}
	prev, err := h.nodes.Get(cl.ManagerServerID)
	if err != nil {
		return c.AbortNotFound("node not found")
	}
	ctx := c.Request().Context()
	served, connectivity := cl.ID, models.ConnectivityEdgeGateway
	if req.Body.Action == "join" {
		if req.Body.TargetClusterID == 0 {
			return c.AbortBadRequest("choose the swarm cluster to join")
		}
		if err := h.cluster.JoinNode(ctx, req.Body.TargetClusterID, prev.ID); err != nil {
			return h.mapErr(c, err, "failed to join the node")
		}
		served, connectivity = req.Body.TargetClusterID, models.ConnectivityCluster
	}
	if prev.Connectivity != connectivity {
		srv, err := h.nodes.SetConnectivity(prev.ID, connectivity)
		if err != nil {
			return h.mapClusterErr(c, err)
		}
		if h.applyConnectivity != nil {
			h.applyConnectivity(ctx, prev, srv)
		}
	}
	if req.Body.Action == "gateway" {
		if err := h.cluster.ConfirmGateway(cl.ID); err != nil {
			return h.mapClusterErr(c, err)
		}
	}
	h.cluster.ResyncRoutes(ctx, served)
	h.record(c, "cluster.convert_ingress", cl.ID)
	return message(c, "node converted")
}

func (h *ClusterHandler) mapClusterErr(c *okapi.Context, err error) error {
	switch {
	case errors.Is(err, cluster.ErrClusterNotFound):
		return c.AbortNotFound("cluster not found")
	case errors.Is(err, cluster.ErrNameTooLong), errors.Is(err, cluster.ErrInvalidLocationCode),
		errors.Is(err, cluster.ErrInvalidVisibility), errors.Is(err, cluster.ErrGatewayNeedsSwarm),
		errors.Is(err, cluster.ErrGatewayNodeNotInCluster),
		errors.Is(err, cluster.ErrGatewayNodeNotSwarmMember),
		errors.Is(err, cluster.ErrInvalidIngressIP), errors.Is(err, cluster.ErrInvalidIngressIPv6),
		errors.Is(err, cluster.ErrInvalidIngressHostname),
		errors.Is(err, node.ErrInvalidConnectivity):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, cluster.ErrInvalidExternalDomain), errors.Is(err, cluster.ErrInvalidCertProvider),
		errors.Is(err, cluster.ErrExternalAccessPinned), errors.Is(err, cluster.ErrInvalidEndpointMode),
		errors.Is(err, cluster.ErrExternalCertNotFound), errors.Is(err, cluster.ErrExternalCertNeedsDomain),
		errors.Is(err, cluster.ErrExternalCertMismatch), errors.Is(err, cluster.ErrExternalCertUnusable):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, cluster.ErrExternalDomainTaken),
		errors.Is(err, cluster.ErrDedicationAckRequired),
		errors.Is(err, cluster.ErrClusterHasForeignWorkloads):
		return c.AbortWithError(409, err)
	default:
		return c.AbortInternalServerError("cluster operation failed", err)
	}
}

// Problem says why it cannot serve them; empty means it can.
type ExternalCertificateOption struct {
	ID          uint      `json:"id"`
	Name        string    `json:"name"`
	DisplayName string    `json:"display_name,omitempty"`
	DNSNames    []string  `json:"dns_names"`
	Source      string    `json:"source"`
	Status      string    `json:"status"`
	NotAfter    time.Time `json:"not_after"`
	Problem     string    `json:"problem,omitempty"`
}

func (h *ClusterHandler) ExternalCertificates(c *okapi.Context) error {
	id, err := resolveID(c.Param("clusterID"), h.cluster.ClusterIDByUID)
	if err != nil {
		return c.AbortBadRequest("invalid cluster id")
	}
	cl, err := h.cluster.Cluster(id)
	if err != nil {
		return h.mapClusterErr(c, err)
	}
	out := []ExternalCertificateOption{}
	if h.systemCerts == nil {
		return ok(c, out)
	}
	certs, err := h.systemCerts.ListSystem()
	if err != nil {
		return c.AbortInternalServerError("failed to list the system workspace's certificates", err)
	}
	for i := range certs {
		cert := &certs[i]
		opt := ExternalCertificateOption{
			ID: cert.ID, Name: cert.Name, DisplayName: cert.DisplayName, DNSNames: cert.DNSNames,
			Source: cert.Source, Status: cert.Status, NotAfter: cert.NotAfter,
		}
		if perr := cluster.ExternalCertProblem(cert, cl.ExternalBaseDomain); perr != nil {
			opt.Problem = perr.Error()
		}
		out = append(out, opt)
	}
	return ok(c, out)
}
