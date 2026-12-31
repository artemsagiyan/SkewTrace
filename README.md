# SkewTrace

Учебная система кросс-уровневого профайлинга распределенных задач. Она
сопоставляет логическую фазу MapReduce или Spark с метриками контейнеров и
узлов, находит перекос данных и показывает, на какой задаче, контейнере и
узле он проявился.

Проект вырос из плана в `PLAN.md`. В текущем виде это рабочий стенд для
диплома: есть генератор сценариев, коррелятор, HTTP API, CLI, встроенная
панель и агент чтения cgroups.

## Что уже работает

- двенадцать воспроизводимых сценариев S1..S12 с эталонной разметкой;
- расчет логических признаков и физического отпечатка контейнера;
- скользящее окно 30 секунд с шагом 15 секунд;
- уровни `info`, `low`, `medium`, `high` и понятные доказательства;
- правила причин: горячий ключ, неделимый вход, деградация узла, нехватка
  памяти, сетевое ограничение, перекос партиций;
- оценка качества данных: покрытие метрик, доля задач, расхождение часов;
- JSON-хранилище с атомарной записью и защитой от повторной отправки батчей;
- HTTP API и Server-Sent Events;
- панель на HTML, CSS и JS, встроенная в бинарник через `embed`, без сборки
  фронтенда и без npm;
- CLI для прогона сценариев, поиска, разбора и экспорта;
- агент, который читает cgroups v1 и v2, кладет данные в локальный буфер и
  отправляет их после восстановления связи;
- сборка стандартной библиотекой Go, без внешних зависимостей;
- готовые Dockerfile, docker-compose и systemd units.

## Быстрый старт

Нужен Go 1.26 или новее.

```bash
go build -buildvcs=false -o bin/skewtrace ./cmd/server
go build -buildvcs=false -o bin/skewctl ./cmd/skewctl
go build -buildvcs=false -o bin/skewagent ./cmd/agent
```

Если каталог `.git` пустой или недоступен, флаг `-buildvcs=false` обязателен.
В обычном рабочем клоне его можно опустить.

Собрать демонстрационные данные и посмотреть сценарии:

```bash
./bin/skewctl scenarios
./bin/skewctl replay --all
./bin/skewctl replay --all --save data/skewtrace.json
./bin/skewctl verify --data data/skewtrace.json
```

Запустить сервер и открыть панель:

```bash
SKEWTRACE_ADMIN_TOKEN=change-me \
SKEWTRACE_INGEST_TOKEN=change-me-too \
./bin/skewtrace -listen 127.0.0.1:8080 -data data/skewtrace.json
```

Панель доступна по адресу `http://127.0.0.1:8080/`. Токен администратора
нужен для подтверждения находок и запуска реплея с записью. Его можно ввести
в браузере при первом изменении или передать через `Authorization: Bearer`.

Если хранилище пустое, сервер можно запустить с флагом `-demo`. Он загрузит
сценарий S3:

```bash
./bin/skewtrace -demo -listen 127.0.0.1:8080 -data data/demo.json
```

## CLI

```text
skewctl scenarios
skewctl replay --scenario S3 [--json] [--save data/skewtrace.json]
skewctl replay --all
skewctl apps --data data/skewtrace.json
skewctl find --data data/skewtrace.json --level high
skewctl inspect fnd_... --data data/skewtrace.json
skewctl export --data data/skewtrace.json --format json --out findings.json
skewctl export --data data/skewtrace.json --format csv --out findings.csv
skewctl health --api http://127.0.0.1:8080
skewctl verify --data data/skewtrace.json
```

Команды `apps`, `find` и `inspect` работают либо с локальным файлом, либо с
API. Для API укажите `--api` и при необходимости `--token`. Если не указано
ни то, ни другое, используется `data/skewtrace.json`.

Коды возврата: 0 при успехе, 1 при ошибке, расхождении сценария с эталоном
или проваленной проверке. Это удобно для CI и для приемочного прогона.

## Что показывает панель

- список приложений с поиском по имени, очереди и пользователю;
- карточка приложения: фазы, задачи, контейнеры и находки;
- временная шкала фаз и окон находок;
- график CPU, сети и диска контейнера, окно находки подсвечено;
- список находок с фильтрами по уровню и статусу;
- доказательства, рекомендации и качество данных;
- подтверждение и отклонение находки;
- запуск сценария с записью в хранилище или без нее.

Обновления приходят через SSE. Если связь с сервером потеряна, индикатор в
верхней части страницы меняет цвет.

## Агент

Агент запускается на узле, где есть cgroups контейнеров YARN.

```bash
SKEWTRACE_SERVER=http://master:8080 \
SKEWTRACE_NODE=worker-1 \
SKEWTRACE_INGEST_TOKEN=change-me-too \
./bin/skewagent
```

Проверить сбор без отправки:

```bash
SKEWTRACE_NODE=worker-1 ./bin/skewagent -print | head -40
```

Один цикл сбора и отправки:

```bash
SKEWTRACE_SERVER=http://master:8080 \
SKEWTRACE_INGEST_TOKEN=change-me-too \
./bin/skewagent -once
```

Агент ищет cgroup по имени, содержащему `container_` или `container-e`.
Поддерживаются оба расположения: cgroups v2 и v1. Если сервер недоступен,
батч остается в каталоге буфера и отправляется на следующем цикле. Буфер
ограничен по размеру, старые файлы удаляются.

Токен приема лучше держать в файле с правами 600:

```bash
printf '%s' 'change-me-too' > /etc/skewtrace/ingest.token
chmod 600 /etc/skewtrace/ingest.token
```

и указать `SKEWTRACE_INGEST_TOKEN_FILE=/etc/skewtrace/ingest.token`.

## Переменные окружения

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `SKEWTRACE_LISTEN` | `:8080` | адрес сервера |
| `SKEWTRACE_DATA` | `data/skewtrace.json` | файл хранилища |
| `SKEWTRACE_ADMIN_TOKEN` | пусто | токен изменений через API |
| `SKEWTRACE_ADMIN_TOKEN_FILE` | пусто | файл с токеном администратора |
| `SKEWTRACE_INGEST_TOKEN` | пусто | токен приема метрик |
| `SKEWTRACE_INGEST_TOKEN_FILE` | пусто | файл с токеном приема |
| `SKEWTRACE_ANALYSIS_INTERVAL` | `5s` | период пересчета находок |
| `SKEWTRACE_AGENT_INTERVAL` | `5s` | период сбора агентом |
| `SKEWTRACE_AGENT_BUFFER` | `/var/lib/skewtrace/buffer` | каталог буфера |
| `SKEWTRACE_AGENT_BUFFER_MB` | `256` | предел буфера в мегабайтах |
| `SKEWTRACE_CGROUP_ROOT` | `/sys/fs/cgroup` | корень cgroups |
| `SKEWTRACE_SERVER` | пусто | адрес сервера для агента |
| `SKEWTRACE_NODE` | имя хоста | идентификатор узла |
| `SKEWTRACE_API` | пусто | адрес API для CLI |

Если токены не заданы, сервер пишет предупреждение в журнал. Для стенда это
допустимо, для любой общей машины нет.

## Как читать находку

Оценки:

- `L` показывает логический перекос по счетчикам задач;
- `P` показывает, насколько выделяется контейнер или узел по физическим
  метрикам;
- `C = 0.65 * L + 0.35 * P` задает итоговый уровень.

Уровни: `info` ниже 0.62, `low` от 0.62, `medium` от 0.75, `high` от 0.82.
Уровень `info` остается в API и в карточке приложения, но в общей ленте его
стоит читать как наблюдение, а не как подтвержденную проблему.

Причина `hot_key_suspected` означает, что распределение работы указывает
на горячий ключ. Метка выбрана с оговоркой, потому что вывод сделан по
распределению задач и счетчикам, без обращения к самим ключам.

Поле `quality` показывает, насколько данным можно доверять:

- `sample_coverage` ниже 0.7 означает, что часть окон неполная;
- `reported_tasks_ratio` ниже 0.6 означает, что логических задач в окне
  меньше, чем в фазе;
- `clock_skew_ms` больше 100 требует проверить синхронизацию времени.

## Проверка

```bash
gofmt -l .
go build -buildvcs=false ./...
go vet ./...
go test ./...
go run -buildvcs=false ./cmd/skewctl replay --all
go run -buildvcs=false ./cmd/skewctl verify --data data/skewtrace.json
```

Флаг `-buildvcs=false` нужен, если каталог `.git` пустой или недоступен.
В обычном рабочем клоне можно собирать без него.

Ожидаемый результат: все двенадцать сценариев совпадают с эталоном, S1 не
создает находку, S7 дает инфраструктурную причину, S8 дает нехватку памяти,
S11 помечает задержку источника, S12 показывает расхождение часов.

## Структура

```text
cmd/
  agent/      сбор метрик cgroups
  server/     HTTP API, анализ, панель
  skewctl/    CLI
internal/
  agent/      чтение cgroups и локальный буфер
  analysis/   прогон коррелятора по снимку
  api/        маршруты, SSE, проверка токенов
  config/     переменные окружения
  correlate/  признаки, окна, правила причин
  model/      общие структуры
  replay/     прогон сценария и сравнение с эталоном
  scenario/   генератор S1..S12
  store/      JSON-хранилище
web/          встроенная панель
deploy/       docker compose и systemd
docs/         метод, руководства, эксперименты
```

## Документация

- `docs/method.md`: формулы, окна и правила расчета;
- `docs/user-guide.md`: расследование находки по шагам;
- `docs/admin-guide.md`: установка, токены, буфер, диагностика;
- `docs/experiments.md`: сценарии, метрики и порядок прогонов;
- `PLAN.md`: исходный план и обоснование решений.
