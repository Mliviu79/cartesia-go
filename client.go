package cartesia

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/zap"
)

// Client is the Cartesia API client.
type Client struct {
	baseURL    *url.URL
	httpClient *http.Client
	apiKey     string
	token      string
	version    string
	maxRetries int
	logger     *zap.Logger
	tracer     trace.Tracer
	// closeWriteBound bounds the close frame a WebSocket writes when it closes.
	closeWriteBound time.Duration

	// Services
	AccessToken        *AccessTokenService
	Agents             *AgentsService
	Datasets           *DatasetsService
	FineTunes          *FineTunesService
	PronunciationDicts *PronunciationDictsService
	STT                *STTService
	TTS                *TTSService
	VoiceChanger       *VoiceChangerService
	Voices             *VoicesService
}

// Version is a Cartesia API version, the date the Cartesia-Version header and
// the WebSocket's cartesia_version parameter carry (for example "2026-08-14").
// The SDK's message types follow the wire format of 2026-03-01 and later.
type Version string

// ErrVersionRequired is returned by [NewClient] when it is given no version.
var ErrVersionRequired = errors.New("cartesia: Cartesia-Version is required")

// NewClient creates a new Cartesia API client that sends version on every
// request and WebSocket. The version has no default: an empty one returns
// [ErrVersionRequired].
func NewClient(apiKey string, version Version, opts ...ClientOption) (*Client, error) {
	if version == "" {
		return nil, ErrVersionRequired
	}
	u, err := url.Parse(DefaultBaseURL)
	if err != nil {
		return nil, fmt.Errorf("cartesia: parse default base URL: %w", err)
	}

	c := &Client{
		baseURL: u,
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
		apiKey:          apiKey,
		version:         string(version),
		maxRetries:      2,
		logger:          zap.NewNop(),
		tracer:          noop.NewTracerProvider().Tracer(""),
		closeWriteBound: defaultCloseWriteBound,
	}

	for _, opt := range opts {
		opt(c)
	}

	c.AccessToken = &AccessTokenService{client: c}
	c.Agents = &AgentsService{
		client: c,
		Calls:  &AgentsCallsService{client: c},
		Metrics: &AgentsMetricsService{
			client:  c,
			Results: &AgentsMetricsResultsService{client: c},
		},
		Deployments: &AgentsDeploymentsService{client: c},
	}
	c.Datasets = &DatasetsService{
		client: c,
		Files:  &DatasetsFilesService{client: c},
	}
	c.FineTunes = &FineTunesService{client: c}
	c.PronunciationDicts = &PronunciationDictsService{client: c}
	c.STT = &STTService{client: c}
	c.TTS = &TTSService{client: c}
	c.VoiceChanger = &VoiceChangerService{client: c}
	c.Voices = &VoicesService{client: c}

	return c, nil
}

// GetStatusResponse is the response from the GET / endpoint.
type GetStatusResponse struct {
	OK      bool   `json:"ok"`
	Version string `json:"version"`
}

// GetStatus returns the API status.
func (c *Client) GetStatus(ctx context.Context) (*GetStatusResponse, error) {
	var res GetStatusResponse
	_, err := c.requestJSON(ctx, http.MethodGet, "/", nil, &res)
	if err != nil {
		return nil, err
	}
	return &res, nil
}
