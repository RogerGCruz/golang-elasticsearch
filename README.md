# Go + Elasticsearch

Exemplo simples para estudar uma API REST em Go gravando e listando products no Elasticsearch rodando localmente via Docker.

## Product

O payload indexado no Elasticsearch usa os campos abaixo:

```json
{
  "sku": "SKU-001",
  "name": "Notebook",
  "category": "Informatica",
  "stock": 12,
  "price": 4599.90
}
```

## Subir o Elasticsearch

```bash
docker compose up -d
```

O container expõe o Elasticsearch em `http://localhost:9200`.

## Rodar a API

```bash
go mod tidy
go run .
```

A API sobe em `http://localhost:8080`.

## Endpoints

### Health

```bash
curl http://localhost:8080/health
```

### Criar product

```bash
curl -X POST http://localhost:8080/products \
  -H "Content-Type: application/json" \
  -d '{
    "sku": "SKU-001",
    "name": "Notebook",
    "category": "Informatica",
    "stock": 12,
    "price": 4599.90
  }'
```

### Listar products

```bash
curl http://localhost:8080/products
```

## O que o exemplo faz

- cria automaticamente o índice `products` se ele ainda não existir
- define mapping para `sku`, `name`, `category`, `stock` e `price`
- usa o `sku` como id do documento no Elasticsearch
- faz refresh após a escrita para facilitar o estudo local

## Observações

- o endpoint `GET /products` usa um `match_all` e retorna até 100 documentos ordenados por `sku`
- como o foco é estudo, tudo está concentrado em um único arquivo sem separar camadas
- se quiser apontar para outro Elasticsearch, defina a variável `ES_URL`
