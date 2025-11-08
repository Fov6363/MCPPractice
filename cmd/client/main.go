package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

type Resource struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Actions     []string `json:"actions"`
}

type jsonRPCResponse struct {
	JSONRPC string           `json:"jsonrpc"`
	Result  *json.RawMessage `json:"result"`
	Error   *jsonRPCError    `json:"error"`
	ID      int              `json:"id"`
}

type jsonRPCError struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data"`
}

type rpcClient struct {
	endpoint string
	http     *http.Client
	counter  int
}

func newRPCClient(endpoint string) *rpcClient {
	return &rpcClient{
		endpoint: endpoint,
		http:     &http.Client{Timeout: 5 * time.Second},
	}
}

func (c *rpcClient) call(method string, params interface{}, out interface{}) error {
	c.counter++
	payload := map[string]interface{}{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
		"id":      c.counter,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var rpcResp jsonRPCResponse
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	if rpcResp.Error != nil {
		return fmt.Errorf("rpc error %d: %s (%v)", rpcResp.Error.Code, rpcResp.Error.Message, rpcResp.Error.Data)
	}
	if out != nil && rpcResp.Result != nil {
		if err := json.Unmarshal(*rpcResp.Result, out); err != nil {
			return fmt.Errorf("unmarshal result: %w", err)
		}
	}
	return nil
}

func main() {
	endpoint := flag.String("endpoint", "http://localhost:8080/rpc", "MCP server RPC endpoint")
	llmModel := flag.String("llm-model", "deepseek-chat", "DeepSeek model to use when summarizing resources")
	goal := flag.String("goal", "查询当前时间", "User request that drives which MCP resource to call")
	flag.Parse()
	client := newRPCClient(*endpoint)

	var listResp struct {
		Resources []Resource `json:"resources"`
	}
	if err := client.call("listResources", map[string]interface{}{}, &listResp); err != nil {
		log.Fatalf("listResources failed: %v", err)
	}
	fmt.Println("Resources exposed by MCP server:")
	for _, res := range listResp.Resources {
		fmt.Printf("- %s (%s): %s | actions=%v\n", res.Title, res.ID, res.Description, res.Actions)
	}

	if len(listResp.Resources) == 0 {
		fmt.Println("Server did not return resources, exiting")
		return
	}

	apiKey := os.Getenv("DEEPSEEK_API_KEY")
	plan := buildActionPlan(*goal, listResp.Resources, apiKey, *llmModel)
	selected, ok := findResourceByID(plan.ResourceID, listResp.Resources)
	if !ok {
		log.Fatalf("resource %s from plan not found", plan.ResourceID)
	}
	fmt.Printf("\nAction plan: use resource %s and actions %v to satisfy goal '%s'\n", selected.ID, plan.Actions, *goal)

	var describeResp struct {
		Resource map[string]interface{} `json:"resource"`
	}
	if err := client.call("describeResource", map[string]string{"resourceId": selected.ID}, &describeResp); err != nil {
		log.Fatalf("describeResource failed: %v", err)
	}
	fmt.Printf("\nDetails for %s: %v\n", selected.ID, describeResp.Resource)

	if apiKey != "" {
		if llmSummary, err := summarizeWithDeepSeek(*llmModel, apiKey, selected, describeResp.Resource); err != nil {
			log.Printf("LLM summary failed: %v", err)
		} else {
			fmt.Printf("\nLLM summary:\n%s\n", llmSummary)
		}
	} else {
		fmt.Println("\nSkipping LLM summary (DEEPSEEK_API_KEY not set)")
	}

	for _, action := range plan.Actions {
		payload := payloadForAction(action, *goal)
		var genericResp map[string]interface{}
		if err := client.call("performAction", map[string]interface{}{"action": action, "payload": payload}, &genericResp); err != nil {
			log.Fatalf("performAction(%s) failed: %v", action, err)
		}
		fmt.Printf("%s action -> %v\n", action, genericResp)
	}

	var pingResp map[string]string
	if err := client.call("ping", map[string]interface{}{}, &pingResp); err != nil {
		log.Fatalf("ping failed: %v", err)
	}
	fmt.Printf("\nPing response: %v\n", pingResp)

	fmt.Println("\nDemo complete ✅")
}

const deepSeekEndpoint = "https://api.deepseek.com/v1/chat/completions"

type actionPlan struct {
	ResourceID string   `json:"resourceId"`
	Actions    []string `json:"actions"`
}

func buildActionPlan(goal string, resources []Resource, apiKey, model string) actionPlan {
	if apiKey != "" {
		if plan, err := choosePlanWithDeepSeek(goal, resources, apiKey, model); err == nil {
			return plan
		}
		log.Printf("LLM planner failed, falling back to heuristics")
	}
	return heuristicPlan(goal, resources)
}

func choosePlanWithDeepSeek(goal string, resources []Resource, apiKey, model string) (actionPlan, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	body, err := json.Marshal(map[string]interface{}{
		"model":           model,
		"response_format": map[string]string{"type": "json_object"},
		"messages": []map[string]string{
			{"role": "system", "content": "Choose the best MCP resource and actions to satisfy the user's goal. Respond with JSON {\"resourceId\":string,\"actions\":[string]}."},
			{"role": "user", "content": fmt.Sprintf("Goal: %s\nResources:%s", goal, mustJSON(resources))},
		},
		"temperature": 0,
	})
	if err != nil {
		return actionPlan{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, deepSeekEndpoint, bytes.NewReader(body))
	if err != nil {
		return actionPlan{}, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return actionPlan{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return actionPlan{}, fmt.Errorf("deepseek planner status %s", resp.Status)
	}
	var dsResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&dsResp); err != nil {
		return actionPlan{}, fmt.Errorf("decode planner response: %w", err)
	}
	if len(dsResp.Choices) == 0 {
		return actionPlan{}, fmt.Errorf("planner returned no choices")
	}
	var plan actionPlan
	if err := json.Unmarshal([]byte(dsResp.Choices[0].Message.Content), &plan); err != nil {
		return actionPlan{}, fmt.Errorf("parse planner json: %w", err)
	}
	if plan.ResourceID == "" || len(plan.Actions) == 0 {
		return actionPlan{}, fmt.Errorf("planner result missing fields")
	}
	return plan, nil
}

func mustJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func heuristicPlan(goal string, resources []Resource) actionPlan {
	goalLower := strings.ToLower(goal)
	for _, res := range resources {
		if res.ID == "time" && (strings.Contains(goalLower, "time") || strings.Contains(goalLower, "时间")) {
			return actionPlan{ResourceID: res.ID, Actions: nonEmptyActions(res)}
		}
	}
	return actionPlan{ResourceID: resources[0].ID, Actions: nonEmptyActions(resources[0])}
}

func nonEmptyActions(res Resource) []string {
	if len(res.Actions) > 0 {
		return res.Actions
	}
	return []string{"ping"}
}

func findResourceByID(id string, resources []Resource) (Resource, bool) {
	for _, r := range resources {
		if r.ID == id {
			return r, true
		}
	}
	return Resource{}, false
}

func payloadForAction(action, goal string) map[string]interface{} {
	switch action {
	case "echo":
		return map[string]interface{}{"message": "User goal: " + goal}
	default:
		return map[string]interface{}{}
	}
}

func summarizeWithDeepSeek(model, apiKey string, res Resource, details map[string]interface{}) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	serialized, err := json.Marshal(details)
	if err != nil {
		return "", fmt.Errorf("serialize details: %w", err)
	}
	prompt := fmt.Sprintf("Given this MCP resource description, write a short user-friendly summary in Chinese. Resource: %s (%s). Details JSON: %s", res.Title, res.ID, serialized)
	body, err := json.Marshal(map[string]interface{}{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": "You are an assistant that summarizes MCP resources."},
			{"role": "user", "content": prompt},
		},
		"temperature": 0.2,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, deepSeekEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("deepseek returned status %s", resp.Status)
	}
	var dsResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&dsResp); err != nil {
		return "", fmt.Errorf("decode deepseek response: %w", err)
	}
	if dsResp.Error != nil {
		return "", fmt.Errorf("deepseek error: %s", dsResp.Error.Message)
	}
	if len(dsResp.Choices) == 0 {
		return "", fmt.Errorf("deepseek returned no choices")
	}
	return dsResp.Choices[0].Message.Content, nil
}
