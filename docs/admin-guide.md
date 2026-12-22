# Установка и обслуживание

## 1. Требования

- Linux, Go 1.26 для сборки;
- cgroups v1 или v2 на узлах с агентом;
- право чтения `/sys/fs/cgroup` и `/proc`;
- открытый порт сервера, например 8080;
- файл с токенами, доступный только сервисному пользователю.

Сервер и агент не требуют JDK, базы данных и внешних библиотек. Для
учебного стенда хватает одной машины и трех фиктивных узлов в сценариях.

## 2. Сборка

```bash
make build
ls -l bin
```

Будут собраны три бинарника: `skewtrace`, `skewctl`, `skewagent`. Флаг
`-buildvcs=false` в Makefile нужен для сборки в каталоге, где `.git`
отсутствует или является пустым каталогом.

## 3. Пользователь и каталоги

```bash
sudo useradd --system --home /var/lib/skewtrace --shell /usr/sbin/nologin skewtrace
sudo install -d -o skewtrace -g skewtrace -m 750 /var/lib/skewtrace
sudo install -d -o root -g skewtrace -m 750 /etc/skewtrace
```

Токены:

```bash
openssl rand -hex 24 | sudo tee /etc/skewtrace/admin.token >/dev/null
openssl rand -hex 24 | sudo tee /etc/skewtrace/ingest.token >/dev/null
sudo chmod 640 /etc/skewtrace/*.token
sudo chown root:skewtrace /etc/skewtrace/*.token
```

Не храните токены в аргументах командной строки: они видны в списке
процессов.

## 4. Сервер

Скопируйте `configs/skewtrace.env.example` в `/etc/skewtrace/skewtrace.env`,
поправьте пути и установите юнит:

```bash
sudo install -m 644 deploy/systemd/skewtrace-server.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now skewtrace-server
systemctl status skewtrace-server
```

Проверка:

```bash
curl -s http://127.0.0.1:8080/api/v1/health | python3 -m json.tool
```

Ответ должен содержать `"status": "ok"` и ненулевые счетчики, если данные
уже загружены.

## 5. Агент

На каждом worker:

```bash
sudo install -m 644 deploy/systemd/skewtrace-agent.service /etc/systemd/system/
sudo install -m 640 configs/agent.env.example /etc/skewtrace/agent.env
sudo editor /etc/skewtrace/agent.env
sudo systemctl daemon-reload
sudo systemctl enable --now skewtrace-agent
```

В `agent.env` обязательно поменяйте `SKEWTRACE_NODE` и адрес сервера.
Токен приема должен совпадать с серверным.

Проверка без отправки:

```bash
sudo -u skewtrace /usr/local/bin/skewagent -print | head -40
```

Если вывод пустой, агент не нашел cgroups. Проверьте:

```bash
find /sys/fs/cgroup -maxdepth 4 -type d -name 'container_*' | head
```

Путь может отличаться от `/sys/fs/cgroup/yarn/...`. Агент ищет по имени
группы, а не по жестко заданному пути, но корень должен быть правильным.

## 6. Токены и доступ

Если токен администратора не задан:

- любые POST-запросы к API разрешены без проверки;
- сервер пишет предупреждение при старте;
- это допустимо только на изолированном стенде.

Если токен приема не задан, агент может отправлять батчи без авторизации.
Для машины, доступной по сети, это недопустимо.

Панель не имеет собственной аутентификации. Она просит токен при первом
изменении и хранит его в `sessionStorage` вкладки. Это не корпоративная
аутентификация. Если панель открыта в общую сеть, поставьте перед ней
reverse proxy с TLS и basic auth.

## 7. Хранилище

Данные лежат в JSON-файле. Запись атомарная: сначала пишется `.tmp`, затем
переименование. Права 600. При остановке сервер сохраняет состояние еще раз.

Ограничения:

- нет конкурентного доступа с нескольких серверов;
- размер файла растет вместе с числом точек;
- нет индексов и агрегатов;
- ручная правка файла возможна, но не рекомендуется.

Для стенда это нормально. Для реального кластера нужен PostgreSQL или
другое хранилище. Интерфейс `store.Store` для этого и выделен.

Резервная копия:

```bash
sudo systemctl stop skewtrace-server
sudo cp /var/lib/skewtrace/skewtrace.json /var/lib/skewtrace/skewtrace.json.bak
sudo systemctl start skewtrace-server
```

Не копируйте файл во время записи без остановки: можно получить
несогласованный снимок.

## 8. Журнал и диагностика

```bash
journalctl -u skewtrace-server -n 100 --no-pager
journalctl -u skewtrace-agent -n 100 --no-pager
```

Типичные проблемы:

| Симптом | Причина | Что делать |
|---|---|---|
| `socket: operation not permitted` | нет прав на порт или сеть | запустить от нужного пользователя, проверить firewall |
| агент пишет пустой список | неверный корень cgroups | проверить `SKEWTRACE_CGROUP_ROOT` |
| `401` при отправке | не совпадает токен | сверить файлы токенов |
| `bad_batch` | неверный JSON или лишние поля | проверить версию агента |
| `too_many_samples` | больше 5000 точек | уменьшить интервал или разбить батч |
| находок нет | мало данных или фаза короче 60 секунд | проверить покрытие и длительность |
| `clock_skew_ms` большой | рассинхронизация часов | включить NTP на узле |

## 9. Обновление

```bash
make build
sudo systemctl stop skewtrace-agent skewtrace-server
sudo install -m 755 bin/skewtrace bin/skewctl /usr/local/bin/
sudo install -m 755 bin/skewagent /usr/local/bin/
sudo systemctl start skewtrace-server
sudo systemctl start skewtrace-agent
```

Формат JSON-хранилища обратно совместим в пределах текущей версии. Если
меняется модель, сначала сделайте копию файла и проверьте `skewctl verify`.

## 10. Docker

Пример `deploy/docker-compose.yml` запускает сервер с демо-данными. Перед
запуском создайте `deploy/secrets/admin.token` и
`deploy/secrets/ingest.token`.

```bash
cd deploy
mkdir -p secrets
printf '%s' 'change-me' > secrets/admin.token
printf '%s' 'change-me-too' > secrets/ingest.token
docker compose up --build
```

Для агента в контейнере нужен доступ к cgroups хоста. Это отдельная задача:
монтирование `/sys/fs/cgroup` только на чтение может не покрыть все версии
cgroups. Проверяйте на конкретном ядре, а не предполагайте.

## 11. Что проверить после установки

- `skewctl health` отвечает;
- панель открывается и показывает приложения;
- `skewctl replay --scenario S3 --save ...` создает находку;
- `skewctl verify` проходит;
- агент отправляет батч, в `/api/v1/health` растет счетчик `ingested`;
- повторная отправка того же батча не увеличивает число точек;
- остановка сервера не теряет буфер агента;
- после запуска агент досылает накопленное.
