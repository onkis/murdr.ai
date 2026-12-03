package scrapingbee

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
	"tiga-bot/pkg/ai"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/google/uuid"
)

type GoogleSearchResult struct {
	MetaData       GoogleSearchMetaData   `json:"meta_data"`
	OrganicResults []GoogleOrganicResults `json:"organic_results"`
	NewsResults    []GoogleNewsItem       `json:"news_results"`
	Questions      []GoogleQuestionItem   `json:"questions"`
}

type GoogleSearchMetaData struct {
	URL                         string `json:"url"`
	NumberOfResults             int    `json:"number_of_results"`
	ZeroResultsForOriginalQuery bool   `json:"zero_results_for_original_query"`
	Location                    string `json:"location"`
	NumberOfOrganicResults      int    `json:"number_of_organic_results"`
	NumberOfAds                 int    `json:"number_of_ads"`
	NumberOfPage                int    `json:"number_of_page"`
}

type GoogleOrganicResults struct {
	URL          string `json:"url"`
	DisplayedURL string `json:"displayed_url"`
	Description  string `json:"description"`
	Position     int    `json:"position"`
	Title        string `json:"title"`
	Domain       string `json:"domain"`
	//Sitelinks    []string      `json:"sitelinks"`
	// Google sends rich_snippet as an object for most results and as an array for
	// some. Nothing reads it, so it is kept as raw JSON rather than decoded.
	RichSnippet json.RawMessage `json:"rich_snippet"`
	Date        any             `json:"date"`
	DateUtc     any             `json:"date_utc"`
}

func (gor GoogleOrganicResults) String() string {
	// Convert the sitelinks slice to a comma-separated string
	// sitelinksStr := strings.Join(gor.Sitelinks, ", ")

	// Convert the RichSnippet map to a string
	// richSnippetStr := fmt.Sprintf("%v", gor.RichSnippet)

	return fmt.Sprintf(
		"GoogleOrganicResults:\n"+
			"URL: %v\n"+
			"Description: %v\n"+
			"Position: %v\n"+
			"Title: %v\n"+
			"Date: %v\n"+
			gor.URL, gor.Description,
		gor.Position, gor.Title, gor.Date,
	)
}

type GoogleNewsItem struct {
	Title    string    `json:"title"`
	Link     string    `json:"link"`
	Source   string    `json:"source"`
	Date     time.Time `json:"date"`
	Position int       `json:"position"`
	Domain   string    `json:"domain"`
	Snippet  string    `json:"snippet"`
}

func (g GoogleNewsItem) String() string {
	return fmt.Sprintf(
		"Title: %s\nLink: %s\nSource: %s\nDate: %s\nPosition: %d\nDomain: %s\nSnippet: %s \n",
		g.Title, g.Link, g.Source, g.Date.Format(time.RFC3339), g.Position, g.Domain, g.Snippet,
	)
}

type GoogleQuestionItem struct {
	Text     string `json:"text"`
	Position any    `json:"position"`
	Answer   string `json:"answer"`
}

// BaseURL is the ScrapingBee API origin; tests point it at a stub server.
var BaseURL = "https://app.scrapingbee.com"

// ErrRequestFailed is returned when the request to ScrapingBee could not be
// made. The cause is logged, not returned: the API key is in the request URL,
// and the caller sends the error text to the agent.
var ErrRequestFailed = errors.New("web search request failed")

// GoogleSearch runs a Google search through ScrapingBee with the org's API
// key and records the credit use for the org and agent.
func GoogleSearch(
	ctx context.Context,
	orgId uuid.UUID,
	agentId uuid.UUID,
	apiKey string,
	search string,
	searchType string,
	numberOfResults int,
	page int,
) (*GoogleSearchResult, error) {
	/* 💂 Validation(s) */
	if ctx == nil {
		return nil, errors.New("ctx is nil | google.go#GoogleSearch")
	}
	if orgId == uuid.Nil {
		return nil, errors.New("orgId is nil | google.go#GoogleSearch")
	}
	if searchType == "" {
		return nil, fmt.Errorf("searchType is empty | google.go#GoogleSearch")
	}
	if numberOfResults > 20 || numberOfResults < 1 {
		numberOfResults = 20
	}
	if page == 0 {
		page = 1
	}

	if apiKey == "" {
		return nil, errors.New("apiKey is empty | google.go#GoogleSearch")
	}

	query := url.Values{}
	query.Set("api_key", apiKey)
	query.Set("search", search)
	query.Set("language", "en")
	query.Set("nb_results", strconv.Itoa(numberOfResults))
	query.Set("page", strconv.Itoa(page))
	if searchType == "news" || searchType == "maps" {
		query.Set("search_type", searchType)
	}
	requestURL := BaseURL + "/api/v1/store/google?" + query.Encode()

	googleSearchResults := GoogleSearchResult{}

	resp, err := resty.New().R().SetContext(ctx).SetResult(&googleSearchResults).Get(requestURL)
	if err != nil {
		// The error text of a failed request holds the URL, and so the key.
		detail := strings.ReplaceAll(err.Error(), url.QueryEscape(apiKey), "REDACTED")
		detail = strings.ReplaceAll(detail, apiKey, "REDACTED")
		log.Printf("scrapingbee google search for org %s: %s", orgId, detail)
		return nil, ErrRequestFailed
	}

	if resp.StatusCode() < 199 || resp.StatusCode() > 299 {
		return nil, fmt.Errorf("non 200 status code: %d from GoogleSearch %s", resp.StatusCode(), resp.Body())
	}

	if trackErr := ai.TrackTokenUse(ctx, database.DB, model.TokenUseTrack{
		OrgId: orgId,
		AgentId: uuid.NullUUID{
			UUID:  agentId,
			Valid: agentId != uuid.Nil,
		},
		EmbeddingModel:   "",
		Feature:          ai.SB_GOOGLE_REQUEST,
		PromptTokens:     0,
		CompletionTokens: 1,
		TotalTokens:      0,
		CreditsUsed:      ai.SB_GOOGLE_REQUEST_CREDIT_COST,
	}); trackErr != nil {
		log.Println("problem tracking token use", trackErr)
	}

	return &googleSearchResults, nil
}
