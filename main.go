package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

type Item struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	Type string `json:"type"`
}

var driver neo4j.DriverWithContext

func main() {
	ctx := context.Background()

	uri := envOrDefault("NEO4J_URI", "neo4j://localhost:7687")
	user := envOrDefault("NEO4J_USER", "neo4j")
	password := envOrDefault("NEO4J_PASSWORD", "password")

	var err error
	driver, err = neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(user, password, ""))
	if err != nil {
		log.Fatalf("failed to create driver: %v", err)
	}
	defer driver.Close(ctx)

	if err := driver.VerifyConnectivity(ctx); err != nil {
		log.Fatalf("failed to connect to neo4j: %v", err)
	}
	log.Println("connected to neo4j")

	if err := seed(ctx); err != nil {
		log.Fatalf("failed to seed data: %v", err)
	}

	http.HandleFunc("POST /items", createItem)
	http.HandleFunc("GET /items", listItems)
	http.HandleFunc("GET /items/{id}", getItem)
	http.HandleFunc("DELETE /items/{id}", deleteItem)

	addr := envOrDefault("ADDR", ":8080")
	log.Printf("listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, nil))
}

func seed(ctx context.Context) error {
	_, err := neo4j.ExecuteQuery(ctx, driver, `
		MERGE (tommy:Item {name: "Tommy"})
		SET tommy.id = coalesce(tommy.id, randomUUID()),
		    tommy.type = "cat"
		MERGE (mathis:Item {name: "Mathis"})
		SET mathis.id = coalesce(mathis.id, randomUUID()),
		    mathis.type = "person"
		MERGE (tommy)-[:BOSS_OF]->(mathis)
	`, nil, neo4j.EagerResultTransformer)
	if err != nil {
		return err
	}
	log.Println("seed data ready: Tommy (cat, boss) -[:BOSS_OF]-> Mathis")
	return nil
}

func createItem(w http.ResponseWriter, r *http.Request) {
	var item Item
	if err := json.NewDecoder(r.Body).Decode(&item); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if item.Name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}

	ctx := r.Context()
	result, err := neo4j.ExecuteQuery(ctx, driver,
		"CREATE (i:Item {id: randomUUID(), name: $name, type: $type}) RETURN i.id AS id, i.name AS name, i.type AS type",
		map[string]any{"name": item.Name, "type": item.Type},
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		http.Error(w, fmt.Sprintf("db error: %v", err), http.StatusInternalServerError)
		return
	}

	created := recordToItem(result.Records[0])
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(created)
}

func listItems(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	result, err := neo4j.ExecuteQuery(ctx, driver,
		"MATCH (i:Item) RETURN i.id AS id, i.name AS name, i.type AS type ORDER BY i.name",
		nil,
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		http.Error(w, fmt.Sprintf("db error: %v", err), http.StatusInternalServerError)
		return
	}

	items := make([]Item, 0, len(result.Records))
	for _, rec := range result.Records {
		items = append(items, recordToItem(rec))
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(items)
}

func getItem(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx := r.Context()

	result, err := neo4j.ExecuteQuery(ctx, driver,
		"MATCH (i:Item {id: $id}) RETURN i.id AS id, i.name AS name, i.type AS type",
		map[string]any{"id": id},
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		http.Error(w, fmt.Sprintf("db error: %v", err), http.StatusInternalServerError)
		return
	}
	if len(result.Records) == 0 {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(recordToItem(result.Records[0]))
}

func deleteItem(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx := r.Context()

	result, err := neo4j.ExecuteQuery(ctx, driver,
		"MATCH (i:Item {id: $id}) DELETE i RETURN count(i) AS deleted",
		map[string]any{"id": id},
		neo4j.EagerResultTransformer,
	)
	if err != nil {
		http.Error(w, fmt.Sprintf("db error: %v", err), http.StatusInternalServerError)
		return
	}

	deleted, _ := result.Records[0].Get("deleted")
	if deleted.(int64) == 0 {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func recordToItem(rec *neo4j.Record) Item {
	id, _ := rec.Get("id")
	name, _ := rec.Get("name")
	typ, _ := rec.Get("type")
	return Item{
		ID:   id.(string),
		Name: name.(string),
		Type: stringOrEmpty(typ),
	}
}

func stringOrEmpty(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
