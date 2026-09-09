package httpsrv

import "net/http"

const (
	statusServing    = "serving"
	statusNotServing = "not_serving"
)

type HealthResponse struct {
	Status string `json:"status" description:"\"serving\" while the server accepts requests, \"not_serving\" while it drains. A draining server answers 503 with \"not_serving\" so a load balancer takes it out of rotation while in-flight requests finish." enum:"serving,not_serving" example:"serving"`
}

// health is deliberately registered without shutdownGuard. A draining server has to keep answering health checks,
// so a load balancer learns it is not serving from the check itself rather than from the generic
// "server is shutting down" every other route answers with.
// The 503 is what takes the instance out of rotation while in-flight requests finish.
func (s *Server) health(_ *http.Request) (*response[HealthResponse], error) {
	if s.shuttingDown.Load() {
		return &response[HealthResponse]{
			Code: http.StatusServiceUnavailable,
			Data: HealthResponse{Status: statusNotServing},
		}, nil
	}

	return &response[HealthResponse]{
		Code: http.StatusOK,
		Data: HealthResponse{Status: statusServing},
	}, nil
}
