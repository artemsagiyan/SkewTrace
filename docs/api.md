# HTTP API

Все ответы в JSON, кроме SSE. Ошибки имеют одинаковый вид:

```json
{"error": "текст", "code": "not_found", "request_id": "..."}
```

Если серверу передан `X-Request-Id`, он возвращается в ошибке. Иначе
генерируется короткий идентификатор.

## Аутентификация

- `GET` и `HEAD` доступны без токена;
- `POST /api/v1/ingest/agent` проверяет токен приема;
- остальные `POST` проверяют токен администратора;
- токен передается в `Authorization: Bearer ...` или, для администратора,
  в `X-SkewTrace-Token`.

Если токен не настроен, проверка отключена. Сервер предупреждает об этом в
журнале.

## Чтение

### `GET /api/v1/health`

Состояние сервиса, счетчики и источники.

### `GET /api/v1/apps?q=word&state=FINISHED`

Список приложений. `q` ищет по идентификатору, имени, пользователю и
очереди. `state` сравнивается без учета регистра.

### `GET /api/v1/apps/{id}`

Карточка приложения: `app`, `phases`, `tasks`, `containers`, `findings`.

### `GET /api/v1/apps/{id}/timeline`

Элементы временной шкалы: фазы и окна находок.

### `GET /api/v1/findings?app_id=...&level=high&status=new&limit=200`

Список находок. `limit` от 1 до 1000, по умолчанию 200.

### `GET /api/v1/findings/{id}`

Находка, фаза и точки контейнера за окно с запасом по времени.

### `GET /api/v1/containers/{id}/metrics?from=...&to=...`

Временной ряд контейнера. Время в RFC3339.

### `GET /api/v1/nodes/{id}/metrics?from=...&to=...`

Временной ряд узла.

### `GET /api/v1/scenarios`

Описание сценариев S1..S12.

### `GET /api/v1/events`

SSE. События: `ready`, `samples`, `finding`, `replay`. Медленный клиент
пропускает кадры, но не блокирует прием данных.

## Изменение

### `POST /api/v1/findings/{id}/ack`

```json
{"status": "acknowledged"}
```

Допустимые значения: `new`, `acknowledged`, `rejected`. Повторный анализ не
сбрасывает статус.

### `POST /api/v1/scenarios/{id}/replay?store=1`

Прогоняет сценарий. Без `store` ничего не пишет в хранилище. С `store=1`
добавляет приложение, контейнеры, задачи, точки и находки.

### `POST /api/v1/ingest/agent`

```json
{
  "node_id": "worker-1",
  "samples": [
    {
      "time": "2026-01-15T10:00:00Z",
      "container_id": "container_...",
      "node_id": "worker-1",
      "cpu_usage_ns": 123,
      "memory_working_set": 456,
      "net_rx_bytes": 0,
      "net_tx_bytes": 0,
      "blk_read_bytes": 789,
      "blk_write_bytes": 10
    }
  ]
}
```

Ограничения: тело до 1 МБ, до 5000 точек, `node_id` обязателен. Точки с
нулевым временем или временем из будущего больше чем на пять минут
отбрасываются. Повторная отправка того же времени для того же ряда
игнорируется.

## Примеры

```bash
curl -s http://127.0.0.1:8080/api/v1/apps | python3 -m json.tool
curl -s 'http://127.0.0.1:8080/api/v1/findings?level=high' | python3 -m json.tool
curl -s http://127.0.0.1:8080/api/v1/findings/fnd_... | python3 -m json.tool
```

Отправка батча:

```bash
curl -X POST http://127.0.0.1:8080/api/v1/ingest/agent \
  -H "Authorization: Bearer $SKEWTRACE_INGEST_TOKEN" \
  -H "Content-Type: application/json" \
  --data @batch.json
```

## Коды ошибок

| Код | HTTP | Когда |
|---|---|---|
| `unauthorized` | 401 | неверный или отсутствующий токен |
| `not_found` | 404 | объект не найден |
| `bad_request` | 400 | неверное тело запроса |
| `bad_status` | 400 | недопустимый статус находки |
| `bad_batch` | 400 | неверный батч агента |
| `too_many_samples` | 413 | больше 5000 точек |
