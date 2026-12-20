package main

import (
	"context"
	"fmt"
	"net"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"

	"github.com/heliantheons/aegis-go/guard"
	reqr "github.com/heliantheons/aegis-go/guard/requirement"
	"github.com/heliantheons/aegis-go/utilities/relation"
	"github.com/heliantheons/common/config"
	"github.com/heliantheons/common/errs"
	"github.com/heliantheons/common/logger"
	"github.com/heliantheons/common/observability"
	hermesconfig "github.com/heliantheons/hermes/config"
	hermes "github.com/heliantheons/hermes/internal"
	hermesgrpc "github.com/heliantheons/hermes/internal/grpc"
	hermesv1 "github.com/heliantheons/hermes/internal/grpc/v1"
)

func main() {
	config.LoadHermes()
	logger.InitWithConfig(logger.Config{
		Format: config.GetLogFormat(),
		Level:  config.GetLogLevel(),
		Debug:  config.IsDebug(),
	})
	defer logger.Sync()
	shutdownTracing, err := observability.Init(context.Background(), observability.Config{ServiceName: "hermes"})
	if err != nil {
		logger.Warnf("初始化 OpenTelemetry 失败，链路追踪保持降级: %v", err)
	}
	defer shutdownTracing()
	if err := hermesconfig.Validate(); err != nil {
		logger.Fatalf("Hermes 配置校验失败: %v", err)
	}
	initTokenManager()

	db := hermesconfig.InitDB()

	services, err := hermes.NewServices(db)
	if err != nil {
		logger.Fatalf("初始化 Hermes 失败: %v", err)
	}
	if db.Dialector.Name() == "postgres" {
		go services.Authz.Broker().RunPGListener(context.Background(), hermesconfig.Cfg().GetString("db.url"))
	}

	grpcServer, lis, err := newGRPCServer(services)
	if err != nil {
		logger.Fatalf("初始化 Hermes gRPC 服务失败: %v", err)
	}
	go serveGRPC(grpcServer, lis)
	startHTTP(services)
}

func initTokenManager() {
	seed, err := hermesconfig.GetAegisSecretKeyBytes()
	if err != nil {
		logger.Fatalf("初始化 Hermes token manager 失败: %v", err)
	}
	if err := guard.NewServiceTokenManager(hermesconfig.GetAegisEndpoint(), hermesconfig.GetAegisAudience(), seed); err != nil {
		logger.Fatalf("初始化 Hermes token manager 失败: %v", err)
	}
}

func newGRPCServer(services *hermes.Services) (*grpc.Server, net.Listener, error) {
	lc := net.ListenConfig{}
	lis, err := lc.Listen(context.Background(), "tcp", ":50051")
	if err != nil {
		return nil, nil, fmt.Errorf("gRPC listen 失败: %w", err)
	}

	s := grpc.NewServer(
		grpc.StatsHandler(observability.GRPCServerStatsHandler()),
		grpc.UnaryInterceptor(errs.UnaryServerInterceptor(nil)),
	)
	hermesv1.RegisterProvisionServiceServer(s, hermesgrpc.NewProvisionServiceServer(services.Provision))
	hermesv1.RegisterResourceServiceServer(s, hermesgrpc.NewResourceServiceServer(services.Resource))
	hermesv1.RegisterKeyServiceServer(s, hermesgrpc.NewKeyServiceServer(services.Key))
	hermesv1.RegisterUserServiceServer(s, hermesgrpc.NewUserServiceServer(services.User))
	return s, lis, nil
}

func serveGRPC(s *grpc.Server, lis net.Listener) {
	logger.Infof("hermes gRPC 服务启动: :50051")
	if err := s.Serve(lis); err != nil {
		logger.Fatalf("gRPC serve 失败: %v", err)
	}
}

func startHTTP(services *hermes.Services) {
	if !config.IsDebug() {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.Use(observability.GinMiddleware("hermes")...)
	r.Use(gin.Recovery())
	r.RedirectTrailingSlash = false

	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})

	handler := hermes.NewHandler(services)

	hermesAud := hermesconfig.GetAegisAudience()
	hermesGuard, err := guard.NewGin(hermesAud)
	if err != nil {
		logger.Fatalf("初始化 Hermes 鉴权中间件失败: %v", err)
	}
	adminRelation := hermesGuard.Require(reqr.Relation(relation.Qualify("admin", "service:"+hermesAud)))
	api := r.Group("/api")
	api.Use(hermesGuard.Require())
	{
		domains := api.Group("/domains")
		{
			domains.GET("", handler.ListDomains)
			domains.POST("", adminRelation, handler.CreateDomain)
			domains.GET("/:domain_id", handler.GetDomain)
			domains.PATCH("/:domain_id", adminRelation, handler.UpdateDomain)
			domains.DELETE("/:domain_id", adminRelation, handler.DeleteDomain)

			domainIDPConfigs := domains.Group("/:domain_id/idp-configs")
			{
				domainIDPConfigs.GET("", handler.ListDomainIDPConfigs)
				domainIDPConfigs.GET("/:idp_type", handler.GetDomainIDPConfig)
				domainIDPConfigs.POST("", adminRelation, handler.CreateDomainIDPConfig)
				domainIDPConfigs.PATCH("/:idp_type", adminRelation, handler.UpdateDomainIDPConfig)
				domainIDPConfigs.DELETE("/:idp_type", adminRelation, handler.DeleteDomainIDPConfig)
			}

			domainServices := domains.Group("/:domain_id/services")
			{
				domainServices.GET("", handler.ListServices)
				domainServices.GET("/:service_id", handler.GetService)
				domainServices.GET("/:service_id/applications", handler.GetServiceApplicationRelations)
				domainServices.GET("/:service_id/applications/:app_id/relations", handler.GetServiceAppRelations)
				domainServices.PUT("/:service_id/applications/:app_id/relations", adminRelation, handler.SetServiceAppRelations)
				domainServices.POST("", adminRelation, handler.CreateService)
				domainServices.PATCH("/:service_id", adminRelation, handler.UpdateService)
				domainServices.DELETE("/:service_id", adminRelation, handler.DeleteService)

				challengeSettings := domainServices.Group("/:service_id/challenge-settings")
				{
					challengeSettings.GET("", handler.ListServiceChallengeSettings)
					challengeSettings.POST("", adminRelation, handler.CreateServiceChallengeSetting)
					challengeSettings.PATCH("/:type", adminRelation, handler.UpdateServiceChallengeSetting)
					challengeSettings.DELETE("/:type", adminRelation, handler.DeleteServiceChallengeSetting)
				}
			}

			domainApps := domains.Group("/:domain_id/applications")
			{
				domainApps.GET("", handler.ListApplications)
				domainApps.GET("/:app_id", handler.GetApplication)
				domainApps.GET("/:app_id/relations", handler.ListApplicationServiceRelations)
				domainApps.GET("/:app_id/idp-configs", handler.ListApplicationIDPConfigs)
				domainApps.POST("", adminRelation, handler.CreateApplication)
				domainApps.PATCH("/:app_id", adminRelation, handler.UpdateApplication)
				domainApps.DELETE("/:app_id", adminRelation, handler.DeleteApplication)
				domainApps.GET("/:app_id/secrets/:secret_type", adminRelation, handler.GetApplicationSecret)
				domainApps.POST("/:app_id/idp-configs", adminRelation, handler.CreateApplicationIDPConfig)
				domainApps.PATCH("/:app_id/idp-configs/:idp_type", adminRelation, handler.UpdateApplicationIDPConfig)
				domainApps.DELETE("/:app_id/idp-configs/:idp_type", adminRelation, handler.DeleteApplicationIDPConfig)

				appServices := domainApps.Group("/:app_id/services/:service_id")
				{
					appServices.GET("/relationships", handler.ListAppServiceRelationships)
					appServices.POST("/relationships", adminRelation, handler.CreateAppServiceRelationship)
					appServices.PATCH("/relationships/:relationship_id", adminRelation, handler.UpdateAppServiceRelationship)
					appServices.DELETE("/relationships/:relationship_id", adminRelation, handler.DeleteAppServiceRelationship)
				}
			}
		}

		relationships := api.Group("/relationships")
		{
			relationships.GET("", handler.ListRelationships)
			relationships.POST("", adminRelation, handler.CreateRelationship)
			relationships.PATCH("", adminRelation, handler.UpdateRelationship)
			relationships.DELETE("", adminRelation, handler.DeleteRelationship)
		}

		serviceAuthz := api.Group("/services/:service_id")
		{
			policies := serviceAuthz.Group("/policies")
			{
				policies.GET("", handler.ListPolicies)
				policies.POST("", adminRelation, handler.CreatePolicy)
				policies.GET("/:policy_id", handler.GetPolicy)
				policies.PATCH("/:policy_id", adminRelation, handler.UpdatePolicy)
				policies.DELETE("/:policy_id", adminRelation, handler.DeletePolicy)
				policies.GET("/:policy_id/references", handler.ListPolicyReferences)
			}

			edges := serviceAuthz.Group("/edges")
			{
				edges.GET("", handler.ListEdges)
				edges.POST("", adminRelation, handler.CreateEdge)
				edges.PATCH("/:edge_id", adminRelation, handler.UpdateEdge)
				edges.DELETE("/:edge_id", adminRelation, handler.DeleteEdge)
			}
		}

		groups := api.Group("/groups")
		{
			groups.GET("", handler.ListGroups)
			groups.GET("/:group_id", handler.GetGroup)
			groups.GET("/:group_id/members", handler.GetGroupMembers)
			groups.POST("", adminRelation, handler.CreateGroup)
			groups.PATCH("/:group_id", adminRelation, handler.UpdateGroup)
			groups.DELETE("/:group_id", adminRelation, handler.DeleteGroup)
			groups.POST("/:group_id/members", adminRelation, handler.SetGroupMembers)
		}

		idpKeys := api.Group("/idp-keys")
		{
			idpKeys.GET("", handler.ListIDPKeys)
			idpKeys.GET("/:idp_type/:t_app_id", handler.GetIDPKey)
			idpKeys.POST("", adminRelation, handler.CreateIDPKey)
			idpKeys.PATCH("/:idp_type/:t_app_id", adminRelation, handler.UpdateIDPKey)
			idpKeys.DELETE("/:idp_type/:t_app_id", adminRelation, handler.DeleteIDPKey)
		}
	}

	addr := fmt.Sprintf(":%d", config.GetServerPort())
	logger.Infof("hermes HTTP 服务启动: %s", addr)
	if err := r.Run(addr); err != nil {
		logger.Fatalf("HTTP 服务启动失败: %v", err)
	}
}
