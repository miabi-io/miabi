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

package main

import (
	"context"
	"os"
	"sync/atomic"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jkaninda/logger"
	"github.com/jkaninda/okapi/okapicli"
	"github.com/miabi-io/miabi/internal/config"
	cronpkg "github.com/miabi-io/miabi/internal/cron"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/enterprise/license"
	"github.com/miabi-io/miabi/internal/leader"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/netguard"
	"github.com/miabi-io/miabi/internal/nodes"
	"github.com/miabi-io/miabi/internal/proxy"
	"github.com/miabi-io/miabi/internal/routes"
	"github.com/miabi-io/miabi/internal/runners"
	"github.com/miabi-io/miabi/internal/services/alerting"
	"github.com/miabi-io/miabi/internal/services/analytics"
	"github.com/miabi-io/miabi/internal/services/application"
	"github.com/miabi-io/miabi/internal/services/backup"
	"github.com/miabi-io/miabi/internal/services/backupsettings"
	"github.com/miabi-io/miabi/internal/services/cluster"
	configsvc "github.com/miabi-io/miabi/internal/services/config"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/services/database"
	"github.com/miabi-io/miabi/internal/services/dbupgrade"
	"github.com/miabi-io/miabi/internal/services/edgegateway"
	"github.com/miabi-io/miabi/internal/services/eventbus"
	"github.com/miabi-io/miabi/internal/services/events"
	"github.com/miabi-io/miabi/internal/services/gitrepo"
	"github.com/miabi-io/miabi/internal/services/gpu"
	"github.com/miabi-io/miabi/internal/services/image"
	"github.com/miabi-io/miabi/internal/services/job"
	"github.com/miabi-io/miabi/internal/services/keyring"
	"github.com/miabi-io/miabi/internal/services/locationmigration"
	"github.com/miabi-io/miabi/internal/services/monitoring"
	"github.com/miabi-io/miabi/internal/services/node"
	"github.com/miabi-io/miabi/internal/services/notify"
	"github.com/miabi-io/miabi/internal/services/placement"
	"github.com/miabi-io/miabi/internal/services/platformbackup"
	"github.com/miabi-io/miabi/internal/services/platformimage"
	"github.com/miabi-io/miabi/internal/services/portforward"
	"github.com/miabi-io/miabi/internal/services/proxyguard"
	"github.com/miabi-io/miabi/internal/services/quota"
	"github.com/miabi-io/miabi/internal/services/registryserver"
	"github.com/miabi-io/miabi/internal/services/replicaset"
	"github.com/miabi-io/miabi/internal/services/restores"
	"github.com/miabi-io/miabi/internal/services/route"
	"github.com/miabi-io/miabi/internal/services/secret"
	"github.com/miabi-io/miabi/internal/services/settings"
	"github.com/miabi-io/miabi/internal/services/volumebackup"
	"github.com/miabi-io/miabi/internal/services/wsbackup"
	dbstorage "github.com/miabi-io/miabi/internal/storage"
	"github.com/miabi-io/miabi/internal/storage/blob"
	"github.com/miabi-io/miabi/internal/storage/logbackfill"
	"github.com/miabi-io/miabi/internal/storage/migration"
	"github.com/miabi-io/miabi/internal/storage/migration/upgrade"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"github.com/miabi-io/miabi/internal/worker"
	"github.com/miabi-io/miabi/pkg/stack/selfcontainer"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// serverResources holds startup-created dependencies so shutdown can release them cleanly.
type serverResources struct {
	db           *gorm.DB
	redis        *redis.Client
	producer     *worker.Producer
	docker       docker.Client
	worker       *asynq.Server
	cron         *cronpkg.Manager
	forward      *portforward.Service
	stopScraper  context.CancelFunc
	stopOrphans  context.CancelFunc
	cancelEvents context.CancelFunc
	stopLeader   func()
	// stopAnalytics stops the analytics consumer and waits for its final flush.
	stopAnalytics func()
	// entitlements is the license/edition snapshot captured at startup for the OnStarted log.
	entitlements enterprise.Entitlements
}

func runServer(cli *okapicli.CLI) {
	cfg := config.New()
	app := cli.Okapi()
	defaultTrustedProxies(cfg)
	if err := cfg.Initialize(app); err != nil {
		logger.Fatal("failed to initialize Miabi", "error", err)
	}

	// Fallback handlers must be registered before the server starts.
	routes.RegisterFallbacks(app)

	res := &serverResources{}

	if err := cli.RunServer(&okapicli.RunOptions{
		ShutdownTimeout: 30 * time.Second,
		OnStart: func() {
			cfg.InitStorage()
			res.db = cfg.Database.DB
			res.redis = cfg.Redis.Client

			crypto.Init(cfg.EncryptionKey)

			netguard.Configure(cfg.WebhookAllowPrivateTargets)
			blob.ConfigureGuard(cfg.BackupAllowPrivateTargets)
			gitrepo.ConfigureTransports(cfg.GitAllowPrivateTargets)

			if err := migration.Run(res.db); err != nil {
				logger.Fatal("failed to run migrations", "error", err)
			}

			// Wired after migrations so the workspace_keys table exists.
			crypto.SetKeyring(keyring.NewService(repositories.NewWorkspaceKeyRepository(res.db)))

			if err := upgrade.Run(context.Background(), res.db, config.Version, upgrade.Options{
				AllowDowngrade: cfg.AllowDowngrade,
			}); err != nil {
				logger.Fatal("failed to run upgrade steps", "error", err)
			}

			// Leader-only: a second control plane on the same Redis stands by instead of doubling scheduled work.
			elector := leader.New(res.redis, "control-plane")
			res.stopLeader = elector.Start(context.Background())

			res.producer = worker.NewProducer(cfg.Redis.Addr, cfg.Redis.Password, cfg.Redis.DB, cfg.WorkerMaxRetries)

			dockerClient, err := docker.New()
			if err != nil {
				logger.Fatal("failed to create docker client", "error", err)
			}
			res.docker = dockerClient
			cfg.ProxyNetwork = node.ResolveAppNetwork(context.Background(), dockerClient, cfg.ProxyNetwork)
			node.SetAppNetwork(cfg.ProxyNetwork)
			node.SetAppNetworkAddressing(cfg.ProxySubnet, cfg.NetworkIPv6, cfg.NetworkIPv6ULAPrefix)
			node.AdoptAppNetworkAddressing(context.Background(), dockerClient)
			serverRepo := repositories.NewServerRepository(res.db)
			nodeService := node.NewService(serverRepo, dockerClient)
			nodeService.Bootstrap(context.Background(), cfg.DockerHost)

			// Remote nodes register a tunneled client when their agent connects.
			var localID uint
			if local, err := serverRepo.FindLocal(); err == nil {
				localID = local.ID
			}
			res.producer.SetLocalID(localID)
			nodeClients := nodes.NewClients(localID, dockerClient)
			// Protect the control-plane container from admin stop/delete; it carries no miabi.* label.
			if selfID := selfcontainer.Detect(); selfID != "" {
				nodeClients.SetLocalSelf(selfID)
				logger.Info("detected control-plane container", "id", selfID)
			}
			nodeManager := nodes.NewManager(nodeClients, nodeService)

			// Refreshed once at boot so CapCluster is correct before the first request.
			clusterRepo := repositories.NewClusterRepository(res.db)
			nodeService.SetClusters(clusterRepo)
			clusterService := cluster.NewService(nodeClients, nodeService)
			clusterService.SetStore(clusterRepo)
			clusterService.SetLeader(elector)
			nodeClients.SetSwarmManagers(clusterService.Manager)
			clusterService.Refresh(context.Background())

			imageResolver := platformimage.New(
				settings.NewProvider(repositories.NewSettingRepository(res.db), nil),
				map[string]string{
					platformimage.KeyGoma:  cfg.NodeGatewayImage,
					platformimage.KeyRelay: cfg.ForwardRelayImage,
				},
			)
			nodeGateway := edgegateway.NewService(repositories.NewWorkspaceRepository(res.db), cfg.ControlURL, cfg.NodeGatewayImage, cfg.ProxyNetwork, cfg.AcmeEmail)
			nodeGateway.SetImageResolver(imageResolver)
			// Remote edge nodes get a per-node Redis instead of the platform one.
			nodeGateway.SetRedis(cfg.Redis.Addr, cfg.Redis.Password)
			// Only meaningful while this process runs the analytics consumer.
			if cfg.AnalyticsEnabled {
				nodeGateway.SetAnalytics(cfg.AnalyticsStream)
			}
			// A manual install yields no volume, so the gateway polls the HTTP provider instead.
			nodeGateway.SetProvidersVolume(
				edgegateway.DetectProvidersVolume(context.Background(), dockerClient, cfg.GomaProviderDir),
			)
			// When set, gateways encrypt sensitive config (middleware rules + TLS) at rest.
			nodeGateway.SetConfigEncryptionKey(cfg.GomaConfigEncryptionKey)
			// A swarm cluster's ingress-node gateway reaches the cluster's apps over its ingress overlay.
			nodeGateway.SetGatewayAttacher(clusterService.AttachNodeGateway)
			nodeGateway.SetClusterGateways(clusterService)
			nodeGateway.SetAgentContainer(nodeClients.SelfContainerID)
			nodeManager.SetOnConnect(func(ctx context.Context, srv *models.Server, token string, dc docker.Client) {

				clusterService.ReaffirmNode(ctx, srv.ID)
				if !edgegateway.AutoDeploy(srv) {
					return
				}
				// Use the recoverable gateway token, not the one-time join token, so redeploys keep working.
				gwToken, err := nodeService.GatewayToken(srv.ID)
				if err != nil {
					logger.Error("failed to mint node gateway token", "node", srv.ID, "node_name", srv.Name, "error", err)
					return
				}
				var redisPw string
				if !srv.IsLocal {
					if pw, perr := nodeService.GatewayRedisPassword(srv.ID); perr == nil {
						redisPw = pw
					}
				}
				if err := nodeGateway.Ensure(ctx, dc, srv, gwToken, redisPw); err != nil {
					logger.Error("failed to deploy node gateway", "node", srv.ID, "node_name", srv.Name, "error", err)
					return
				}
				nodeService.MarkGatewayDeployed(srv.ID)
			})
			nodeManager.SetOnRemove(func(ctx context.Context, srv *models.Server, dc docker.Client) {
				if srv.Connectivity != models.ConnectivityEdgeGateway {
					return
				}
				nodeGateway.Teardown(ctx, dc)
			})

			var proxyMgr proxy.Manager
			if cfg.GomaProviderDir != "" {
				proxyMgr = proxy.NewGoma(cfg.GomaProviderDir)
				logger.Info("using Goma file-provider proxy", "dir", cfg.GomaProviderDir)
			} else {
				proxyMgr = proxy.NewMemory()
				logger.Warn("no MIABI_GOMA_PROVIDER_DIR set; using in-memory proxy (dev only)")
			}

			// In-process bus shared by the embedded worker (publishes) and the SSE handlers (subscribe).
			bus := eventbus.New()

			// Shared by the embedded worker (writes) and the SSE/download handlers (read); nil when off.
			logStore := cfg.BuildLogStore()

			// Unrecorded when the store is disabled, so enabling it later still backfills.
			if err := logbackfill.Run(context.Background(), res.db, logStore, cfg.LogStore.TailBytes, config.Version); err != nil {
				logger.Error("log store: backfill failed (will retry next boot)", "error", err)
			}

			// Run `miabi worker` separately to scale out deploy processing.
			appEventRepo := repositories.NewApplicationRepository(res.db)
			eventRepo := repositories.NewAppEventRepository(res.db)
			eventsSvc := events.NewService(eventRepo, bus)
			// Record events fan out to workspace webhooks and channels via background tasks.
			eventsSvc.SetNotifier(notify.NewDispatcher(res.producer))
			// Redis holds the crash-loop/cooldown state.
			alertNamer := alerting.AppNameFunc(func(id uint) string {
				if a, err := appEventRepo.FindByID(id); err == nil && a != nil {
					if a.DisplayName != "" {
						return a.DisplayName
					}
					return a.Name
				}
				return ""
			})
			alertEngine := alerting.NewEngine(
				repositories.NewAlertRepository(res.db),
				repositories.NewNotificationInboxRepository(res.db),
				repositories.NewWorkspaceRepository(res.db),
				alertNamer, bus, alerting.NewRedisCounter(res.redis),
			)
			alertEngine.SetDatabaseNamer(alerting.DatabaseNameFunc(func(id uint) string {
				if inst, err := repositories.NewDatabaseRepository(res.db).FindByID(id); err == nil && inst != nil {
					return inst.Name
				}
				return ""
			}))
			alertEngine.SetCertLister(repositories.NewCertificateRepository(res.db))
			alertEngine.SetVolumeLister(repositories.NewVolumeRepository(res.db))
			alertEngine.SetSystemAdmins(repositories.NewUserRepository(res.db))
			eventsSvc.SetAppGone(appGone(res.db))
			eventsSvc.SetAlertSink(alertEngine)
			// The runner manager is wired after InitRoutes returns it.
			palerter := &platformAlerter{
				e:  alertEngine,
				ws: repositories.NewWorkspaceRepository(res.db),
			}
			nodeManager.AddStatusListener(palerter.NodeStatus)
			// Runners are scanned, not hooked: tunnels re-form too often, so offline/online are debounced by 2m.
			alertEngine.SetSystemWorkspace(palerter.systemWorkspace)
			alertEngine.SetRunnerLister(repositories.NewRunnerRepository(res.db))
			// The routes build their own guard, but only after the scan loop has started.
			alertEngine.SetIsolationLister(isolationScanner{proxyguard.NewService(proxyguard.Deps{
				Clients: nodeClients, Servers: serverRepo, Clusters: repositories.NewClusterRepository(res.db),
				Apps: repositories.NewApplicationRepository(res.db), Routes: repositories.NewRouteRepository(res.db),
				Databases: repositories.NewDatabaseRepository(res.db), Workspaces: repositories.NewWorkspaceRepository(res.db),
			})})
			// Quota-scan and backup-outcome alerts are wired below, once their services exist.
			webhookRepo := repositories.NewWebhookRepository(res.db)
			webhookDeliveryRepo := repositories.NewWebhookDeliveryRepository(res.db)
			channelRepo := repositories.NewNotificationChannelRepository(res.db)
			notifyRegistry := notify.NewRegistry()
			fanoutHandler := worker.NewFanoutHandler(webhookRepo, channelRepo, eventRepo, res.producer, res.redis)
			webhookHandler := worker.NewWebhookDeliverHandler(webhookRepo, webhookDeliveryRepo, eventRepo, appEventRepo, repositories.NewDatabaseRepository(res.db))
			channelHandler := worker.NewChannelSendHandler(channelRepo, eventRepo, appEventRepo, repositories.NewDatabaseRepository(res.db), notifyRegistry)
			secretService := secret.NewService(repositories.NewSecretRepository(res.db))
			// Must apply the same domain-verification gate as the HTTP service, or a deploy re-renders unverified routes live.
			deployRouteSvc := route.NewService(repositories.NewRouteRepository(res.db), repositories.NewMiddlewareRepository(res.db), repositories.NewApplicationRepository(res.db), repositories.NewReleaseRepository(res.db), serverRepo, proxyMgr)
			deployRouteSvc.SetDomains(repositories.NewDomainRepository(res.db))
			deployRouteSvc.SetWorkspacePolicy(repositories.NewWorkspaceRepository(res.db))
			// A replica is removed seconds after the route drops it, sooner than an edge gateway's next poll.
			deployRouteSvc.SetEdgeReloader(routes.NewEdgeReloader(res.redis, deployRouteSvc, nodeService, nodeGateway, serverRepo, repositories.NewClusterRepository(res.db)))
			deployHandler := worker.NewDeployHandler(
				repositories.NewApplicationRepository(res.db),
				repositories.NewDeploymentRepository(res.db),
				repositories.NewReleaseRepository(res.db),
				repositories.NewRegistryRepository(res.db),
				repositories.NewGitRepoRepository(res.db),
				repositories.NewPortBindingRepository(res.db),
				repositories.NewVolumeRepository(res.db),
				repositories.NewStackEnvVarRepository(res.db),
				repositories.NewRouteRepository(res.db),
				nodeClients, bus,
				deployRouteSvc,
				eventsSvc,
				res.producer,
				secretService,
			)
			deployHandler.SetLogStore(logStore)
			deployHandler.SetManagedEnv(managedEnvSource(res.db))
			deployHandler.SetDeployLock(worker.NewRedisDeployLock(res.redis))
			deployHandler.SetConfigs(configsvc.NewService(repositories.NewConfigRepository(res.db)))
			dbRepo := repositories.NewDatabaseRepository(res.db)
			dbService := database.NewService(dbRepo, nodeClients, res.producer)
			dbService.SetEventBus(bus)                // same bus as the HTTP service → worker phase changes reach open SSE streams
			dbService.SetImageResolver(imageResolver) // honor admin image overrides on worker-side provisioning
			// Provisioning and upgrades run here, so this instance records their outcomes.
			dbService.SetEventRecorder(eventsSvc)
			provisionHandler := worker.NewProvisionDBHandler(dbService)

			upgradeAppService := application.NewService(
				repositories.NewApplicationRepository(res.db),
				repositories.NewDeploymentRepository(res.db),
				repositories.NewReleaseRepository(res.db),
				repositories.NewVolumeRepository(res.db),
				repositories.NewRouteRepository(res.db),
				repositories.NewNetworkRepository(res.db),
				repositories.NewStackRepository(res.db),
				repositories.NewAppPortRepository(res.db),
				repositories.NewAppEventRepository(res.db),
				nodeClients,
				res.producer,
				eventsSvc,
			)
			upgradeAppService.SetPortBindings(repositories.NewPortBindingRepository(res.db))
			upgradeAppService.SetStackEnv(repositories.NewStackEnvVarRepository(res.db))
			deployRouteSvc.SetAddressListener(upgradeAppService.MarkAddressConsumers)
			upgradeBackupService := backup.NewService(repositories.NewBackupRepository(res.db), dbRepo, nodeClients)
			upgradeBackupService.SetDDLRunner(dbService)
			upgradeBackupService.SetImageResolver(imageResolver)
			upgradeBackupService.SetLogStore(logStore)
			upgradeBackupService.SetEventRecorder(eventsSvc)
			dbService.SetAppController(dbupgrade.AppController(upgradeAppService))
			dbService.SetLogicalBackup(dbupgrade.Backup(upgradeBackupService))
			upgradeHandler := worker.NewUpgradeDBHandler(dbService)
			jobHandler := worker.NewJobHandler(
				repositories.NewJobRepository(res.db),
				repositories.NewApplicationRepository(res.db),
				repositories.NewStackEnvVarRepository(res.db),
				repositories.NewRouteRepository(res.db),
				repositories.NewRegistryRepository(res.db),
				nodeClients,
				secretService,
			)
			jobHandler.SetLogStore(logStore)
			jobHandler.SetManagedEnv(managedEnvSource(res.db))

			securityQuota := quota.NewService(
				repositories.NewPlanRepository(res.db),
				repositories.NewWorkspaceQuotaRepository(res.db),
				repositories.NewApplicationRepository(res.db),
				repositories.NewVolumeRepository(res.db),
				dbRepo,
				cfg.PlanEnforcement,
			)
			jobHandler.SetDeployWait(repositories.NewDeploymentRepository(res.db), repositories.NewReleaseRepository(res.db))
			releaseJobs := job.NewService(repositories.NewJobRepository(res.db), repositories.NewApplicationRepository(res.db), repositories.NewReleaseRepository(res.db), nodeClients, res.producer, 3600)
			releaseJobs.SetQuota(securityQuota)
			releaseJobs.SetDeployments(repositories.NewDeploymentRepository(res.db))
			releaseJobs.SetVolumes(repositories.NewVolumeRepository(res.db), job.NodeNames(repositories.NewServerRepository(res.db)))
			deployHandler.SetReleaseHook(releaseJobs.ReleaseActivated)
			deployHandler.SetPreRelease(jobHandler, releaseJobs)
			deployHandler.SetDatabases(dbRepo)
			jobHandler.SetFailureHook(releaseJobs.RunFailed)
			// Restricted profile is Enterprise-only; without it every workspace is clamped to the image's user.
			edition := enterprise.New(res.db, enterprise.LicenseSource{File: cfg.LicenseFile, Token: cfg.License}, cfg.DeploymentURL(), installIDOf(res.db))
			securityQuota.SetEdition(edition)
			securityQuota.SetForceNonRoot(cfg.ForceNonRootUser)
			securityQuota.SetCPUOvercommit(cfg.QuotaCPUOvercommit)
			res.entitlements = edition.Entitlements()
			var registryForQuota atomic.Pointer[registryserver.Service]
			alertEngine.SetQuotaLister(quotaScanner{
				ws:       repositories.NewWorkspaceRepository(res.db),
				q:        securityQuota,
				apps:     repositories.NewApplicationRepository(res.db),
				vols:     repositories.NewVolumeRepository(res.db),
				dbs:      dbRepo,
				registry: &registryForQuota,
			})
			securityResolver := newSecurityResolver(cfg, securityQuota)
			grantGuard := newGrantGuard(cfg.ContainerGrantsEnabled, repositories.NewWorkspaceRepository(res.db), securityQuota)
			deployHandler.SetSecurity(securityResolver, cfg.SecurityInitImage)
			deployHandler.SetGrantGuard(grantGuard)
			routedGuard := proxyguard.NewPolicy(repositories.NewServerRepository(res.db), repositories.NewWorkspaceRepository(res.db))
			deployHandler.SetRoutedGuard(routedGuard)
			deployHandler.SetHostMountGuard(newHostMountGuard(repositories.NewWorkspaceRepository(res.db)))
			deployHandler.SetBuilderPolicy(securityQuota)
			poolPlacement := placement.NewService(repositories.NewClusterRepository(res.db), repositories.NewServerRepository(res.db), nil)
			poolPlacement.SetPolicy(securityQuota)
			deployHandler.SetPoolPolicy(poolPlacement)
			if cfg.AnalyticsEnabled {
				deployHandler.SetCanaryGuard(analytics.NewCanaryGuard(repositories.NewAnalyticsRepository(res.db)))
			}
			deployHandler.SetStorageClasses(repositories.NewStorageClassRepository(res.db))
			gpuScheduler := gpu.NewService(
				repositories.NewGPUDeviceRepository(res.db),
				repositories.NewServerRepository(res.db),
				repositories.NewApplicationRepository(res.db),
				nodeClients,
				gpu.Config{Enabled: cfg.GPUEnabled, NvidiaRuntime: cfg.NvidiaRuntime, ProbeImage: cfg.GPUProbeImage},
			)
			gpuScheduler.SetQuota(securityQuota)
			deployHandler.SetGPU(gpuScheduler)
			replicaRepo := repositories.NewAppReplicaRepository(res.db)
			replicaPlanner := &replicaset.Planner{
				Servers: serverRepo, Replicas: replicaRepo, Volumes: repositories.NewVolumeRepository(res.db), Clusters: clusterRepo,
				Clients: nodeClients, Cluster: clusterService, Pools: poolPlacement, GPUs: gpuScheduler,
			}
			deployHandler.SetReplicas(replicaRepo, replicaPlanner)
			deployHandler.SetReplicaNodeNames(func(id uint) string {
				if srv, err := serverRepo.FindByID(id); err == nil {
					return srv.Label()
				}
				return ""
			})
			deployRouteSvc.SetReplicas(replicaRepo)
			jobHandler.SetGPU(gpuScheduler)
			jobHandler.SetSecurity(securityResolver, cfg.SecurityInitImage)
			jobHandler.SetGrantGuard(grantGuard)
			jobHandler.SetRoutedGuard(routedGuard)
			subnetAllocator := newSubnetAllocator(cfg, res.db)
			deployHandler.SetAllocator(subnetAllocator)
			clusterService.SetAllocator(subnetAllocator)
			dbService.SetAllocator(subnetAllocator)
			upgradeBackupService.SetAllocator(subnetAllocator)
			dbService.SetSwarmNetworks(clusterService)
			deployHandler.SetClusterConcurrency(cfg.WorkerConcurrency / 2)
			jobHandler.SetAllocator(subnetAllocator)
			// A routed app joins the ingress overlay so the central gateway reaches it without a published host port.
			deployHandler.SetCluster(clusterService)
			jobHandler.SetCluster(clusterService)
			deployRouteSvc.SetCluster(clusterService)
			wireDeployCertificates(deployRouteSvc, clusterService, res.db)
			deployHandler.SetBuildProvenance(
				imageResolver,
				image.NewService(repositories.NewImageRepository(res.db), repositories.NewReleaseRepository(res.db)),
			)
			registryDistributor := registryserver.NewService(
				repositories.NewRegistrySettingsRepository(res.db), imageResolver,
				clusterService,
				nil, repositories.NewWorkspaceRepository(res.db), nil, cfg.ProxyNetwork, cfg.ControlURL, cfg.Registry,
			)

			registryDistributor.SetInternalNetwork(cfg.InternalNetwork)
			registryDistributor.SetEntitlements(edition)
			deployHandler.SetDistributor(registryDistributor)
			jobHandler.SetDistributor(registryDistributor)
			deployHandler.SetNodeNamer(func(swarmNodeID string) string {
				if srv, err := repositories.NewServerRepository(res.db).FindBySwarmNodeID(swarmNodeID); err == nil {
					return srv.Name
				}
				return ""
			})
			wireDeployPortPolicy(deployHandler, res.db, edition, cfg)
			volumeBackupSvc := volumebackup.NewService(repositories.NewVolumeBackupRepository(res.db), repositories.NewVolumeRepository(res.db), nodeClients, cfg.ProxyNetwork)
			volumeBackupSvc.SetImageResolver(imageResolver) // honor admin override for the volume-bkup image
			volumeBackupSvc.SetS3Provider(backupsettings.NewService(repositories.NewWorkspaceBackupSettingsRepository(res.db)))
			volumeBackupSvc.SetLogStore(logStore)
			volumeBackupSvc.SetInternalNetwork(cfg.InternalNetwork)
			volumeBackupSvc.SetAlerter(volumeAlerter{alertEngine})
			volumeBackupSvc.SetReporter(alerting.NewBackupReporter(alerting.NewWorkspaceNotifier(
				repositories.NewWorkspaceRepository(res.db), repositories.NewNotificationInboxRepository(res.db), bus)))
			volumeBackupHandler := worker.NewVolumeBackupHandler(volumeBackupSvc)

			pbHost, pbPort, pbName, pbUser, pbPass, pbSSL := cfg.Database.PostgresConn()
			platformBackupSvc := platformbackup.NewService(
				repositories.NewPlatformBackupRepository(res.db),
				repositories.NewPlatformBackupSetRepository(res.db),
				repositories.NewPlatformBackupSettingsRepository(res.db),
				nodeClients,
				platformbackup.DBConn{Host: pbHost, Port: pbPort, Name: pbName, User: pbUser, Password: pbPass, SSLMode: pbSSL},
				cfg.ProxyNetwork,
			)
			platformBackupSvc.SetInternalNetwork(cfg.InternalNetwork)
			platformBackupSvc.SetImageResolver(imageResolver)
			platformBackupSvc.SetLogStore(logStore)
			// Without the env overlay a MIABI_PLATFORM_BACKUP_*-only deployment fails every run with "no S3 target".
			platformBackupSvc.SetEnv(cfg.PlatformBackup)
			// upgradeBackupService's DDL runner lets a tenant restore recreate a database before loading a dump.
			platformBackupSvc.EnableTenantCapture(res.db, upgradeBackupService)
			platformBackupHandler := worker.NewPlatformBackupHandler(platformBackupSvc)

			pipelineHandler := worker.NewPipelineHandler(
				repositories.NewPipelineRepository(res.db),
				repositories.NewApplicationRepository(res.db),
				repositories.NewDeploymentRepository(res.db),
				repositories.NewGitRepoRepository(res.db),
				image.NewService(repositories.NewImageRepository(res.db), repositories.NewReleaseRepository(res.db)),
				nodeClients, bus, res.producer,
			)
			pipelineHandler.SetLogStore(logStore)
			pipelineHandler.SetSecrets(secretService)
			// Filled by InitRoutes with the control manager, which exists only after the subscribers start.
			removals := &events.RemovalHook{}
			// Filled once the replica reconciler exists.
			replicaKicks := &events.RemovalHook{}
			eventCtx, cancelEvents := context.WithCancel(context.Background())
			res.cancelEvents = cancelEvents
			go events.NewSubscriber(dockerClient, appEventRepo, repositories.NewReleaseRepository(res.db), dbRepo, eventsSvc).SetRemovedHook(removals).SetReplicaHook(replicaKicks).Run(eventCtx)
			nodeManager.SetSubscriber(func(ctx context.Context, nodeID uint, dc docker.Client) {
				logger.Info("starting node event subscriber", "node", nodeID)
				events.NewSubscriber(dc, appEventRepo, repositories.NewReleaseRepository(res.db), dbRepo, eventsSvc).SetRemovedHook(removals).SetReplicaHook(replicaKicks).Run(ctx)
			})

			// Direct-access nodes have no inbound tunnel, so their clients are built up front and polled.
			go nodeManager.LoadDirect(eventCtx, 30*time.Second)

			// Picks up cluster mode or swarm membership changes made out of band.
			go clusterService.RefreshLoop(eventCtx, 30*time.Second)

			go elector.While(eventCtx, alertEngine.ScanLoop)

			// A standalone worker joins the same consumer group, so events are rolled up exactly once.
			if cfg.AnalyticsEnabled {
				analyticsConsumer := worker.NewAnalyticsConsumer(
					res.redis,
					repositories.NewRouteRepository(res.db),
					repositories.NewAnalyticsRepository(res.db),
					cfg.AnalyticsStream, analyticsConsumerName("server"),
					time.Duration(cfg.AnalyticsFlushSeconds)*time.Second, analyticsRetention(cfg, edition),
					analytics.NewLiveTracker(res.redis, liveWindow(cfg)),
				)

				res.stopAnalytics = analyticsConsumer.Start(eventCtx)
			}

			backupRepo := repositories.NewBackupRepository(res.db)
			backupService := backup.NewService(backupRepo, dbRepo, nodeClients)
			backupService.SetAllocator(subnetAllocator)
			backupService.SetImageResolver(imageResolver)
			backupService.SetLogStore(logStore)
			backupService.SetAlerter(backupAlerter{alertEngine})

			backupService.SetReporter(alerting.NewBackupReporter(alerting.NewWorkspaceNotifier(
				repositories.NewWorkspaceRepository(res.db),
				repositories.NewNotificationInboxRepository(res.db), bus)))

			backupService.SetEventRecorder(eventsSvc)
			res.cron = cronpkg.NewManager(backupService, dbRepo, backupRepo, repositories.NewDatabaseBackupSetRepository(res.db), backupsettings.NewService(repositories.NewWorkspaceBackupSettingsRepository(res.db)))
			res.cron.SetLeader(elector)
			res.cron.Start()
			_ = res.cron.RegisterTask("backup_stale", 0, "Close abandoned backup runs", "@every 5m", backupService.FailStale)
			_ = res.cron.RegisterTask("restore_stale", 0, "Close abandoned restores", "@every 5m",
				restores.NewRunner(repositories.NewRestoreRepository(res.db)).FailStale)

			if logStore.Enabled() {
				_ = res.cron.RegisterTask("logstore", 0, "Log retention sweep", "@daily", func() error {
					n, err := logStore.Sweep(time.Now())
					if err == nil && n > 0 {
						logger.Info("log store: swept expired logs", "removed", n)
					}
					return err
				})
			}

			// Tunnels belong to the process their agent dialled, so every process sweeps its own.
			_ = res.cron.RegisterLocalTask("node-health", 0, "Node health sweep", "@every 1m", func() error {
				nodeManager.ReconcileHealth(context.Background())
				return nil
			})

			var runnerDispatcher *runners.Dispatcher

			var wsBundleSvc *wsbackup.Service
			var migrationSvc *locationmigration.Service
			var registrySvc *registryserver.Service
			res.forward, runnerDispatcher, _, wsBundleSvc, migrationSvc, registrySvc = routes.InitRoutes(app, res.db, res.redis, cfg, res.producer, dockerClient, nodeService, nodeManager, nodeGateway, clusterService, bus, proxyMgr, res.cron, logStore, removals, replicaKicks, eventsSvc)
			registryForQuota.Store(registrySvc)

			// This process holds the runner tunnels, so it dispatches builds; must be wired before the worker starts.
			pipelineHandler.SetRunnerDispatch(runnerDispatcher, repositories.NewWorkspaceRepository(res.db), cfg.Registry.Host, registryDistributor, cfg.RunnerWaitTimeout)
			pipelineHandler.SetVersions(newVersionService(res.db, registryDistributor))
			deployHandler.SetBuildDispatch(runnerDispatcher, cfg.Registry.Host, cfg.RunnerWaitTimeout)
			// Every replica sweeps: a run is adopted only where its runner's tunnel is, so replicas never contend.
			orphanCtx, stopOrphans := context.WithCancel(context.Background())
			res.stopOrphans = stopOrphans
			go pipelineHandler.RunOrphanSweep(orphanCtx, 10*time.Second)
			// The routes' registry service, not registryDistributor: its usage cache is the one pushes fill.
			if registrySvc != nil {
				pipelineHandler.SetPushGate(registrySvc)
				deployHandler.SetPushGate(registrySvc)
			}

			// A leaked lease counts against runner concurrency forever, so a free runner would never be scheduled.
			_ = res.cron.RegisterTask("runner-lease-sweep", 0, "Runner lease sweep", "@every 1m", func() error {
				expired, err := runnerDispatcher.SweepExpiredLeases(time.Now())
				if err != nil {
					return err
				}
				if len(expired) > 0 {
					logger.Info("runner lease sweep released expired leases", "count", len(expired))
				}
				return nil
			})

			// Only this worker shares a process with agent and runner tunnels, so only it consumes the remote-node queue.
			res.worker = worker.NewServer(cfg.Redis.Addr, cfg.Redis.Password, cfg.Redis.DB, cfg.WorkerConcurrency, true)
			if err := res.worker.Start(worker.NewMux(deployHandler, provisionHandler, upgradeHandler, fanoutHandler, webhookHandler, channelHandler, jobHandler, volumeBackupHandler, pipelineHandler, platformBackupHandler, worker.NewWorkspaceBundleHandler(wsBundleSvc), worker.NewLocationMigrationHandler(migrationSvc))); err != nil {
				logger.Fatal("failed to start embedded worker", "error", err)
			}

			replicaReconciler := replicaset.NewReconciler(replicaset.Config{
				Apps: repositories.NewApplicationRepository(res.db), Releases: repositories.NewReleaseRepository(res.db),
				Replicas: replicaRepo, Servers: serverRepo, Clients: nodeClients, Picker: replicaPlanner, Runtime: deployHandler,
				Lock: worker.NewRedisDeployLock(res.redis), Routes: deployRouteSvc, Events: eventsSvc, LostAfter: 2 * time.Minute,
			})
			replicaKicks.Set(replicaReconciler.Kick)
			nodeManager.AddStatusListener(func(uint, string, bool) { replicaReconciler.Kick(0) })
			go elector.While(eventCtx, replicaReconciler.Run)

			if cfg.MetricsEnabled {
				scrapeCtx, cancel := context.WithCancel(context.Background())
				res.stopScraper = cancel
				mon := monitoring.NewService(
					repositories.NewApplicationRepository(res.db),
					repositories.NewReleaseRepository(res.db),
					dbRepo,
					nil,
					nil,
					repositories.NewMetricRepository(res.db),
					nodeClients,
				)
				mon.SetReplicas(replicaRepo)
				go elector.While(scrapeCtx, func(ctx context.Context) {
					mon.StartScraper(ctx,
						time.Duration(cfg.MetricsScrapeSeconds)*time.Second,
						time.Duration(cfg.MetricsRetentionHours)*time.Hour)
				})
			}
		},
		OnStarted: func() {
			logger.Info("Miabi Server started",
				"version", config.Version,
				"commit", config.CommitID,
				"built", config.BuildDate,
				"edition", res.entitlements.Edition,
				"license", res.entitlements.State,
				"port", cfg.Port)
			// Warn at boot so a degraded license doesn't hide until a paid feature silently stops working.
			if res.entitlements.Edition == enterprise.EditionEnterprise && res.entitlements.State != string(license.StateValid) {
				logger.Warn("Enterprise license is not fully active — check the license page",
					"state", res.entitlements.State, "binding_error", res.entitlements.BindingError)
			}
		},
		OnShutdown: func() {
			shutdownServer(res)
		},
	}); err != nil {
		logger.Fatal("server error", "error", err)
	}
}

// installIDOf returns the deployment's stable Install ID, generating it on first call.
func installIDOf(db *gorm.DB) string {
	id, _ := dbstorage.EnsureInstallID(db)
	return id
}

// Unique per process so pending-message ownership is per-process when workers share the group.
func analyticsConsumerName(role string) string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "node"
	}
	return role + "-" + host
}

// Evaluated per prune, so a license change applies without a restart.
func analyticsRetention(cfg *config.Config, edition enterprise.EE) func() int {
	return func() int {
		return enterprise.ClampAnalyticsRetention(cfg.AnalyticsRetentionDays, edition.Entitlements().AnalyticsRetentionDays())
	}
}

// liveWindow resolves how long a visitor counts as live, so the consumer and API agree.
func liveWindow(cfg *config.Config) time.Duration {
	return time.Duration(cfg.AnalyticsLiveWindowSeconds) * time.Second
}

func shutdownServer(res *serverResources) {
	if res.stopOrphans != nil {
		res.stopOrphans()
	}
	if res.stopScraper != nil {
		res.stopScraper()
	}
	if res.cancelEvents != nil {
		res.cancelEvents()
	}
	// Flush first: the open minute buckets exist only in the consumer until it stops.
	if res.stopAnalytics != nil {
		res.stopAnalytics()
	}
	if res.cron != nil {
		res.cron.Stop()
	}
	// Released as soon as the singleton work is stopped, so a standby needn't wait out the lease.
	if res.stopLeader != nil {
		res.stopLeader()
	}
	if res.forward != nil {
		res.forward.Shutdown()
	}
	if res.worker != nil {
		res.worker.Shutdown()
	}
	if res.docker != nil {
		_ = res.docker.Close()
	}
	if res.producer != nil {
		_ = res.producer.Close()
	}
	if res.redis != nil {
		_ = res.redis.Close()
	}
	if res.db != nil {
		if sqlDB, err := res.db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}
	logger.Info("Miabi Server stopped")
}

func appGone(db *gorm.DB) func(id uint) bool {
	return func(id uint) bool {
		var status []string
		if err := db.Model(&models.Application{}).Where("id = ?", id).Pluck("status", &status).Error; err != nil {
			return false
		}
		return len(status) == 0 || status[0] == string(models.AppStatusDeleting)
	}
}
