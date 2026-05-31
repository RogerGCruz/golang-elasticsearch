package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	elasticsearch "github.com/elastic/go-elasticsearch/v8"
)

const indexName = "products"

type Product struct {
	SKU      string  `json:"sku"`
	Name     string  `json:"name"`
	Category string  `json:"category,omitempty"`
	Stock    int     `json:"stock"`
	Price    float64 `json:"price"`
}

type server struct {
	es *elasticsearch.Client
}

func main() {
	esURL := getenv("ES_URL", "http://localhost:9200")
	port := getenv("PORT", "8080")

	es, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{esURL},
	})
	if err != nil {
		log.Fatalf("erro ao criar client do elasticsearch: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := ensureIndex(ctx, es); err != nil {
		log.Fatalf("erro ao preparar indice %s: %v", indexName, err)
	}

	srv := &server{es: es}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", srv.health)
	mux.HandleFunc("POST /products", srv.createProduct)
	mux.HandleFunc("GET /products", srv.listProducts)

	addr := ":" + port
	log.Printf("api ouvindo em %s", addr)
	log.Printf("elasticsearch em %s", esURL)
	if err := http.ListenAndServe(addr, logRequest(mux)); err != nil {
		log.Fatalf("erro no servidor http: %v", err)
	}
}

func ensureIndex(ctx context.Context, es *elasticsearch.Client) error {
	res, err := es.Indices.Exists([]string{indexName}, es.Indices.Exists.WithContext(ctx))
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusOK {
		return nil
	}

	if res.StatusCode != http.StatusNotFound {
		body, _ := io.ReadAll(res.Body)
		return fmt.Errorf("falha ao verificar indice: status=%d body=%s", res.StatusCode, strings.TrimSpace(string(body)))
	}

	mapping := map[string]any{
		"mappings": map[string]any{
			"dynamic": "strict",
			"properties": map[string]any{
				"sku": map[string]any{
					"type": "keyword",
				},
				"name": map[string]any{
					"type": "text",
				},
				"category": map[string]any{
					"type": "keyword",
				},
				"stock": map[string]any{
					"type": "integer",
				},
				"price": map[string]any{
					"type": "float",
				},
			},
		},
	}

	payload, err := json.Marshal(mapping)
	if err != nil {
		return err
	}

	createRes, err := es.Indices.Create(indexName, es.Indices.Create.WithBody(bytes.NewReader(payload)), es.Indices.Create.WithContext(ctx))
	if err != nil {
		return err
	}
	defer createRes.Body.Close()

	if createRes.IsError() {
		body, _ := io.ReadAll(createRes.Body)
		return fmt.Errorf("falha ao criar indice: status=%s body=%s", createRes.Status(), strings.TrimSpace(string(body)))
	}

	return nil
}

func (s *server) createProduct(w http.ResponseWriter, r *http.Request) {
	var product Product
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&product); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "payload invalido"})
		return
	}

	if err := validateProduct(product); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	payload, err := json.Marshal(product)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao serializar product"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	res, err := s.es.Index(
		indexName,
		bytes.NewReader(payload),
		s.es.Index.WithContext(ctx),
		s.es.Index.WithDocumentID(product.SKU),
		s.es.Index.WithRefresh("true"),
	)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "erro ao enviar documento ao elasticsearch"})
		return
	}
	defer res.Body.Close()

	if res.IsError() {
		body, _ := io.ReadAll(res.Body)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("elasticsearch retornou erro: %s", strings.TrimSpace(string(body)))})
		return
	}

	writeJSON(w, http.StatusCreated, product)
}

func (s *server) listProducts(w http.ResponseWriter, r *http.Request) {
	query := map[string]any{
		"query": map[string]any{
			"match_all": map[string]any{},
		},
		"size": 100,
		"sort": []map[string]any{{
			"sku": map[string]any{"order": "asc"},
		}},
	}

	payload, err := json.Marshal(query)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao montar consulta"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	res, err := s.es.Search(
		s.es.Search.WithContext(ctx),
		s.es.Search.WithIndex(indexName),
		s.es.Search.WithBody(bytes.NewReader(payload)),
	)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "erro ao consultar elasticsearch"})
		return
	}
	defer res.Body.Close()

	if res.IsError() {
		body, _ := io.ReadAll(res.Body)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("elasticsearch retornou erro: %s", strings.TrimSpace(string(body)))})
		return
	}

	var response struct {
		Hits struct {
			Hits []struct {
				Source Product `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}

	if err := json.NewDecoder(res.Body).Decode(&response); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao ler resposta do elasticsearch"})
		return
	}

	products := make([]Product, 0, len(response.Hits.Hits))
	for _, hit := range response.Hits.Hits {
		products = append(products, hit.Source)
	}

	writeJSON(w, http.StatusOK, products)
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	res, err := s.es.Info(s.es.Info.WithContext(ctx))
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "down", "error": err.Error()})
		return
	}
	defer res.Body.Close()

	if res.IsError() {
		body, _ := io.ReadAll(res.Body)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "down", "error": strings.TrimSpace(string(body))})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func validateProduct(product Product) error {
	switch {
	case strings.TrimSpace(product.SKU) == "":
		return errors.New("sku é obrigatório")
	case strings.TrimSpace(product.Name) == "":
		return errors.New("name é obrigatório")
	case product.Stock < 0:
		return errors.New("stock não pode ser negativo")
	case product.Price < 0:
		return errors.New("price não pode ser negativo")
	default:
		return nil
	}
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Printf("erro ao escrever resposta: %v", err)
	}
}

func logRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("%s %s", r.Method, r.URL.Path)
		next.ServeHTTP(w, r)
	})
}

func getenv(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}
