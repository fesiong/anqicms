package graphql

import (
	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/controller"
)

// RegisterRoutes 注册GraphQL API路由
func RegisterRoutes(api iris.Party) {
	// GraphQL API 路由组
	// GraphQL 端点。与其它公开只读 REST 接口（/api/archive/list 等）一样，
	// 必须挂 CheckApiOpen，否则 GraphQL 会绕过站点的「API接口」开关
	// （controller.CheckApiOpen 在 Safe.APIOpen != 1 时直接返回、不调 ctx.Next()）。
	api.Post("/graphql", controller.CheckApiOpen, GraphQLHandler)

	// GraphQL Playground (可选，用于开发调试)
	api.Get("/playground", GraphQLPlaygroundHandler)
}
