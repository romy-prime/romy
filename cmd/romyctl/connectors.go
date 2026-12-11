package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

type connectorCLIInstance struct {
	ID              string `json:"id"`
	TypeID          string `json:"type_id"`
	Name            string `json:"name"`
	Enabled         bool   `json:"enabled"`
	BaseURL         string `json:"base_url"`
	ComputeTag      string `json:"compute_tag,omitempty"`
	TagBadge        string `json:"tag_badge,omitempty"`
	DisplayLabel    string `json:"display_label,omitempty"`
	Ownership       string `json:"ownership"`
	OwnershipStatus string `json:"ownership_status,omitempty"`
	Connectivity    string `json:"connectivity"`
	Readiness       string `json:"readiness,omitempty"`
	Version         string `json:"version,omitempty"`
	CheckedAt       string `json:"checked_at,omitempty"`
}

type connectorCLICapability struct {
	OperationID string `json:"operation_id"`
	Declared    string `json:"declared"`
	Observed    string `json:"observed"`
	CheckedAt   string `json:"checked_at,omitempty"`
	Evidence    string `json:"evidence,omitempty"`
	Detail      string `json:"detail,omitempty"`
}

type connectorChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type connectorChatMessageList []connectorChatMessage

func (messages *connectorChatMessageList) String() string {
	return fmt.Sprintf("%d message(s)", len(*messages))
}

func (messages *connectorChatMessageList) Set(value string) error {
	role, content, ok := strings.Cut(value, ":")
	if !ok {
		return errors.New("chat message must use role:content format")
	}
	*messages = append(*messages, connectorChatMessage{
		Role: strings.TrimSpace(role), Content: content,
	})
	return nil
}

type connectorStringList []string

func (s *connectorStringList) String() string {
	return strings.Join(*s, ",")
}

func (s *connectorStringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

func connectorsCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) == 0 {
		return errors.New("usage: romyctl connectors types|list|show|capabilities|health|generate|chat")
	}

	switch args[0] {
	case "types":
		if len(args) != 1 {
			return errors.New("usage: romyctl connectors types")
		}
		var response struct {
			ConnectorTypes []json.RawMessage `json:"connector_types"`
		}
		if err := c.get("/api/v1/connector-types", &response); err != nil {
			return err
		}
		return printValue(response.ConnectorTypes, true)

	case "list":
		if len(args) != 1 {
			return errors.New("usage: romyctl connectors list")
		}
		var response struct {
			Connectors []connectorCLIInstance `json:"connectors"`
		}
		if err := c.get("/api/v1/connectors", &response); err != nil {
			return err
		}
		if jsonOutput {
			return printValue(response.Connectors, true)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tTYPE\tDISPLAY\tENABLED\tOWNERSHIP\tCONNECTIVITY")
		for _, item := range response.Connectors {
			label := item.DisplayLabel
			if label == "" {
				label = item.Name
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%t\t%s\t%s\n",
				item.ID, item.TypeID, label, item.Enabled,
				item.Ownership, item.Connectivity)
		}
		return w.Flush()

	case "show":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return errors.New("usage: romyctl connectors show <connector-id>")
		}
		var response json.RawMessage
		path := "/api/v1/connectors/" + url.PathEscape(args[1])
		if err := c.get(path, &response); err != nil {
			return err
		}
		return printValue(response, true)

	case "capabilities":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return errors.New("usage: romyctl connectors capabilities <connector-id>")
		}
		var response struct {
			ConnectorID  string                   `json:"connector_id"`
			Capabilities []connectorCLICapability `json:"capabilities"`
			Detail       string                   `json:"detail,omitempty"`
		}
		path := "/api/v1/connectors/" + url.PathEscape(args[1]) + "/capabilities"
		if err := c.get(path, &response); err != nil {
			return err
		}
		if jsonOutput {
			return printValue(response, true)
		}
		if response.Detail != "" {
			fmt.Println(response.Detail)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "OPERATION\tDECLARED\tOBSERVED\tEVIDENCE\tDETAIL")
		for _, item := range response.Capabilities {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
				item.OperationID, item.Declared, item.Observed, item.Evidence, item.Detail)
		}
		return w.Flush()

	case "health":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return errors.New("usage: romyctl connectors health <connector-id>")
		}
		var response struct {
			OK          bool `json:"ok"`
			Observation struct {
				InstanceID   string `json:"instance_id"`
				TypeID       string `json:"type_id"`
				Connectivity string `json:"connectivity"`
				Readiness    string `json:"readiness,omitempty"`
				Version      string `json:"version,omitempty"`
				CheckedAt    string `json:"checked_at,omitempty"`
				Evidence     string `json:"evidence,omitempty"`
				Detail       string `json:"detail,omitempty"`
			} `json:"observation"`
		}
		path := "/api/v1/connectors/" + url.PathEscape(args[1]) + "/health"
		if err := c.postWithTimeout(path, nil, &response, 20*time.Second); err != nil {
			return err
		}
		if jsonOutput {
			return printValue(response.Observation, true)
		}
		obs := response.Observation
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tTYPE\tCONNECTIVITY\tREADINESS\tVERSION\tEVIDENCE\tDETAIL")
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			obs.InstanceID, obs.TypeID, obs.Connectivity, obs.Readiness,
			obs.Version, obs.Evidence, obs.Detail)
		return w.Flush()

	case "generate":
		return connectorGenerateCommand(c, args[1:], jsonOutput)

	case "chat":
		return connectorChatCommand(c, args[1:], jsonOutput)

	default:
		return fmt.Errorf("unknown connectors command %q; run 'romyctl help'", args[0])
	}
}

func connectorGenerateCommand(c *apiClient, args []string, jsonOutput bool) error {
	fs := flag.NewFlagSet("connectors generate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	backend := fs.String("backend", "", "connector instance ID")
	model := fs.String("model", "", "model identifier")
	prompt := fs.String("prompt", "", "completion prompt")
	temperature := fs.Float64("temperature", 0, "sampling temperature")
	topP := fs.Float64("top-p", 0, "top-p sampling value")
	maxTokens := fs.Int("max-tokens", 0, "maximum completion tokens")
	var stop connectorStringList
	fs.Var(&stop, "stop", "stop sequence (repeatable)")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || strings.TrimSpace(*backend) == "" ||
		strings.TrimSpace(*model) == "" || strings.TrimSpace(*prompt) == "" {
		return errors.New("usage: romyctl connectors generate --backend <id> --model <name> --prompt <text> [--temperature n] [--top-p n] [--max-tokens n] [--stop sequence]")
	}

	type generateRequest struct {
		Model       string   `json:"model"`
		Prompt      string   `json:"prompt"`
		Temperature *float64 `json:"temperature,omitempty"`
		TopP        *float64 `json:"top_p,omitempty"`
		MaxTokens   *int     `json:"max_tokens,omitempty"`
		Stop        []string `json:"stop,omitempty"`
	}
	request := generateRequest{
		Model:  *model,
		Prompt: *prompt,
		Stop:   stop,
	}

	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "temperature":
			request.Temperature = temperature
		case "top-p":
			request.TopP = topP
		case "max-tokens":
			request.MaxTokens = maxTokens
		}
	})

	var response struct {
		OK     bool `json:"ok"`
		Result struct {
			Text         string `json:"text"`
			Done         bool   `json:"done"`
			FinishReason string `json:"finish_reason"`
			Usage        *struct {
				PromptTokens     int64 `json:"prompt_tokens"`
				CompletionTokens int64 `json:"completion_tokens"`
				TotalTokens      int64 `json:"total_tokens"`
			} `json:"usage"`
		} `json:"result"`
	}

	path := "/api/v1/connectors/" + url.PathEscape(*backend) + "/inference/generate"
	if err := c.postWithTimeout(path, request, &response, 2*time.Minute); err != nil {
		return err
	}
	if jsonOutput {
		return printValue(response.Result, true)
	}

	fmt.Println(response.Result.Text)
	if response.Result.FinishReason != "" {
		fmt.Fprintf(os.Stderr, "finish: %s\n", response.Result.FinishReason)
	}
	if response.Result.Usage != nil {
		fmt.Fprintf(os.Stderr, "tokens: prompt=%d completion=%d total=%d\n",
			response.Result.Usage.PromptTokens,
			response.Result.Usage.CompletionTokens,
			response.Result.Usage.TotalTokens)
	}
	return nil
}

func connectorChatCommand(c *apiClient, args []string, jsonOutput bool) error {
	fs := flag.NewFlagSet("connectors chat", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	backend := fs.String("backend", "", "connector instance ID")
	model := fs.String("model", "", "model identifier")
	temperature := fs.Float64("temperature", 0, "sampling temperature")
	topP := fs.Float64("top-p", 0, "top-p sampling value")
	maxTokens := fs.Int("max-tokens", 0, "maximum completion tokens")
	var messages connectorChatMessageList
	var stop connectorStringList
	fs.Var(&messages, "message", "chat message as role:content (repeat in conversation order)")
	fs.Var(&stop, "stop", "stop sequence (repeatable)")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || strings.TrimSpace(*backend) == "" ||
		strings.TrimSpace(*model) == "" || len(messages) == 0 {
		return errors.New("usage: romyctl connectors chat --backend <id> --model <name> --message role:content [--message role:content] [--temperature n] [--top-p n] [--max-tokens n] [--stop sequence]")
	}

	type chatRequest struct {
		Model       string                 `json:"model"`
		Messages    []connectorChatMessage `json:"messages"`
		Temperature *float64               `json:"temperature,omitempty"`
		TopP        *float64               `json:"top_p,omitempty"`
		MaxTokens   *int                   `json:"max_tokens,omitempty"`
		Stop        []string               `json:"stop,omitempty"`
	}
	request := chatRequest{Model: *model, Messages: messages, Stop: stop}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "temperature":
			request.Temperature = temperature
		case "top-p":
			request.TopP = topP
		case "max-tokens":
			request.MaxTokens = maxTokens
		}
	})

	var response struct {
		OK     bool `json:"ok"`
		Result struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			Done         bool   `json:"done"`
			FinishReason string `json:"finish_reason"`
			Usage        *struct {
				PromptTokens     int64 `json:"prompt_tokens"`
				CompletionTokens int64 `json:"completion_tokens"`
				TotalTokens      int64 `json:"total_tokens"`
			} `json:"usage"`
		} `json:"result"`
	}
	path := "/api/v1/connectors/" + url.PathEscape(*backend) + "/inference/chat"
	if err := c.postWithTimeout(path, request, &response, 2*time.Minute); err != nil {
		return err
	}
	if jsonOutput {
		return printValue(response.Result, true)
	}
	fmt.Println(response.Result.Message.Content)
	if response.Result.FinishReason != "" {
		fmt.Fprintf(os.Stderr, "finish: %s\n", response.Result.FinishReason)
	}
	if response.Result.Usage != nil {
		fmt.Fprintf(os.Stderr, "tokens: prompt=%d completion=%d total=%d\n",
			response.Result.Usage.PromptTokens,
			response.Result.Usage.CompletionTokens,
			response.Result.Usage.TotalTokens)
	}
	return nil
}
