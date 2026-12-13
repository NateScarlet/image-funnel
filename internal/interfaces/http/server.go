package http

import (
	"net"
	"net/http"
	"net/netip"
	"strings"

	appdevice "main/internal/application/device"
	appimage "main/internal/application/image"
	"main/internal/infrastructure/urlconv"
	"main/internal/tokenrw"

	"github.com/gorilla/mux"
	"github.com/rs/cors"
	"go.uber.org/zap"
)

type Server struct {
	logger           *zap.Logger
	signer           *urlconv.Signer
	variantRetriever imageVariantRetriever
	sourceProbe      appimage.SourceProbe
	graphqlHandler   http.Handler
	playground       http.Handler
	absRootDir       string
	frontendDir      string
	corsHosts        []string
	trustedIPs       []netip.Prefix
	trustedProxies   []netip.Prefix
	// envelopeHandler/envelopePath 仅在自托管模式注入；为零时不注册接收端点
	envelopeHandler http.Handler
	envelopePath    string
	isDev           bool
}

func NewServer(
	logger *zap.Logger,
	signer *urlconv.Signer,
	variantRetriever imageVariantRetriever,
	sourceProbe appimage.SourceProbe,
	graphqlHandler http.Handler,
	playground http.Handler,
	absRootDir string,
	frontendDir string,
	corsHosts []string,
	trustedIPs []netip.Prefix,
	trustedProxies []netip.Prefix,
	envelopeHandler http.Handler,
	envelopePath string,
	isDev bool,
) *Server {
	return &Server{
		logger:           logger,
		signer:           signer,
		variantRetriever: variantRetriever,
		sourceProbe:      sourceProbe,
		graphqlHandler:   graphqlHandler,
		playground:       playground,
		absRootDir:       absRootDir,
		frontendDir:      frontendDir,
		corsHosts:        corsHosts,
		trustedIPs:       trustedIPs,
		trustedProxies:   trustedProxies,
		envelopeHandler: envelopeHandler,
		envelopePath:    envelopePath,
		isDev:           isDev,
	}
}

// newRouter 构建全部 HTTP 路由。抽出成独立方法使「自托管模式才注册 envelope 端点」
// 可以在不监听端口的情况下被测试。
func (s *Server) newRouter() *mux.Router {
	r := mux.NewRouter()

	r.HandleFunc("/graphql", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			f := s.negotiateFormat(r, "application/json", "text/html")
			if f == "text/html" {
				s.playground.ServeHTTP(w, r)
				return
			}
		}
		s.graphqlHandler.ServeHTTP(w, r)
	})

	// 图片访问 URL 形如 /image/<sig>/<relPath>?<params>，签名与路径都是路径段，
	// 故按前缀匹配后由 handler 自行从 RequestURI 解析（不取 mux 变量：
	// 其值为解码后结果，无法区分 %2F 与 /，而签名校验依赖原始字形）
	//
	// 裸 /image 也交给同一 handler：前缀路由不匹配它，若不注册会落入 SPA catch-all
	// 得到 200 HTML；交给 handler 则按「格式残缺」统一返回 403
	imageHandler := handleImage(s.logger, s.signer, s.variantRetriever, s.sourceProbe, s.absRootDir)
	r.HandleFunc("/image", imageHandler)
	r.PathPrefix(urlconv.ImageURLPrefix).HandlerFunc(imageHandler)

	if s.envelopeHandler != nil && s.envelopePath != "" {
		r.Path(s.envelopePath).Methods(http.MethodPost).Handler(s.envelopeHandler)
	}

	addStaticRoutes(r, s.frontendDir)
	return r
}

func (s *Server) Serve(listener net.Listener) error {
	handler := cors.New(cors.Options{
		AllowOriginFunc: func(origin string) bool {
			return (s.isDev && isDevOriginAllowed(origin)) || isOriginAllowed(origin, "", s.corsHosts)
		},
		AllowedMethods:   []string{"GET", "HEAD", "POST", "OPTIONS"},
		AllowedHeaders:   []string{"Content-Type", "Authorization", "X-Apollo-Tracing", "Apollo-Query-Plan", "Token-Transfer"},
		AllowCredentials: true,
	}).Handler(s.newRouter())

	// Real IP middleware
	next := handler
	handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		remoteIPStr := req.RemoteAddr
		if host, _, err := net.SplitHostPort(req.RemoteAddr); err == nil {
			remoteIPStr = host
		}

		remoteIP, err := netip.ParseAddr(remoteIPStr)
		if err == nil {
			isTrustedProxy := false
			for _, prefix := range s.trustedProxies {
				if prefix.Contains(remoteIP) {
					isTrustedProxy = true
					break
				}
			}

			if isTrustedProxy {
				if xff := req.Header.Get("X-Forwarded-For"); xff != "" {
					ips := strings.Split(xff, ",")
					if len(ips) > 0 {
						realIP := strings.TrimSpace(ips[0])
						req.RemoteAddr = realIP
					}
				} else if xri := req.Header.Get("X-Real-IP"); xri != "" {
					req.RemoteAddr = strings.TrimSpace(xri)
				}

				// Re-parse after overriding
				if host, _, err := net.SplitHostPort(req.RemoteAddr); err == nil {
					remoteIPStr = host
				} else {
					remoteIPStr = req.RemoteAddr
				}
				remoteIP, err = netip.ParseAddr(remoteIPStr)
			}

			if err == nil {
				isTrustedIP := false
				for _, prefix := range s.trustedIPs {
					if prefix.Contains(remoteIP) {
						isTrustedIP = true
						break
					}
				}
				ctx := req.Context()
				ctx = appdevice.WithTrustedIP(ctx, isTrustedIP)
				ctx = appdevice.WithRemoteIP(ctx, remoteIPStr)
				req = req.WithContext(ctx)
			}
		}

		next.ServeHTTP(w, req)
	})

	s.logger.Info("starting server",
		zap.String("addr", listener.Addr().String()),
		zap.String("rootDir", s.absRootDir),
		zap.String("frontendDir", s.frontendDir),
	)

	handler = tokenrw.TransferMiddleware(handler)

	return http.Serve(listener, handler)
}

func (s *Server) negotiateFormat(r *http.Request, formats ...string) string {
	accept := r.Header.Get("Accept")
	if accept == "" && len(formats) > 0 {
		return formats[0]
	}

	for _, format := range formats {
		if strings.Contains(accept, format) {
			return format
		}
	}

	if len(formats) > 0 {
		return formats[0]
	}

	return ""
}
