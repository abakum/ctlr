# Удаление шорткатов при uninstall (KDE и GNOME), без запроса перезапуска в KDE

## Контекст

- Установщик KDE уже закоммичен: `bf4258a`. `installKDEShortcuts` / `installKDECommandShortcut`
  в `cmd/ctlr/shortcuts_linux.go` создают `~/.local/share/kglobalaccel/ctlr-layout-{1,2}.desktop`
  и регистрируют в `org.kde.kglobalaccel` действие
  `['ctlr-layout-N.desktop', '_launch', 'ctlr: layout N', 'ctlr: layout N']` с `Ctrl+N`.
- Если `Ctrl+N` занят штатным действием KDE `Switch keyboard layout to <раскладка>`,
  установщик забирает у него сочетание (`setForeignShortcut(nativeID, [])`).
- Установщик GNOME: `installGNOMEWaylandShortcuts` (`shortcuts_linux.go:13`) пишет в dconf
  `/org/gnome/settings-daemon/plugins/media-keys/custom-keybindings` пути
  `…/custom-keybindings/ctlr-layout-N/` с ключами `name`, `binding`, `command`.
- `ctlr uninstall` → `removeAutostart()` (`cmd/ctlr/for_linux.go:523`). Сейчас удаляет только
  `~/.config/autostart/ctlr.desktop` и расширение GNOME (`uninstallGNOMEExtension`,
  `gnome_linux.go:341`). Шорткаты ни в KDE, ни в GNOME не удаляются.

## Решения

1. **KDE: без запроса перезапуска.** После установки шорткатов не предлагать перезапуск
   дисплейного менеджера и не печатать «start a new graphical session»: пользователь подтвердил,
   что шорткаты работают сразу. `offerDisplayManagerRestart` для GNOME не менять.
2. **Install отбирает, uninstall удаляет.** При uninstall удалять только действия и записи
   самого ctlr. Сочетание, которое install забрал у штатного действия KDE, **не возвращать**:
   у штатного действия остаётся то состояние, в которое его привёл install.
3. **Uninstall идемпотентен и безопасен вне рабочего стола.** Если шорткатов ctlr нет, сеанс не KDE
   или `dconf` недоступен — ничего не делать и не считать ошибкой.

## Задачи

1. `cmd/ctlr/shortcuts_linux.go` — установщик KDE
   - В `installKDEShortcuts` убрать сообщение и вызов `offerDisplayManagerRestart`.
   - Удалить ставший лишним параметр `changed` у `installKDECommandShortcut` и импорт `bufio`.
2. `cmd/ctlr/shortcuts_linux.go` — `uninstallKDEShortcuts() error`
   - Подключиться к сессионной шине через `inputSourceLabelBus`; если не получилось — удалить файлы
     и вернуть ошибку шины (не блокировать удаление).
   - Для N = 1, 2: прочитать `org.kde.KGlobalAccel.shortcut(id)` для действия ctlr.
     Если ответ непустой — вызвать `org.kde.KGlobalAccel.unregister("ctlr-layout-N.desktop", "_launch")`.
   - Удалить файл `ctlr-layout-N.desktop` из `<XDG_DATA_HOME или ~/.local/share>/kglobalaccel/`
     (отсутствие файла — не ошибка). Вынести вычисление каталога в общую функцию, которую
     использует и install, чтобы пути не разошлись.
   - Ошибки D-Bus и удаления файлов объединять через `errors.Join`.
3. `cmd/ctlr/shortcuts_linux.go` — `uninstallGNOMEWaylandShortcuts() error`
   - Если `dconf` нет в PATH — вернуть nil.
   - Прочитать список `custom-keybindings`; разобрать тем же регулярным выражением, что и install.
     Если ответ пуст или не разбирается — вернуть nil, чужую конфигурацию не трогать.
   - Если в списке нет путей `…/ctlr-layout-N/` — вернуть nil.
   - Иначе: `dconf reset -f <путь>ctlr-layout-N/` для каждого ctlr-пути, затем записать список без
     них (`dconf write <ключ> <список>`; пустой список записывать как `[]`).
4. `cmd/ctlr/for_linux.go`, `removeAutostart()`: после `uninstallGNOMEExtension()` вызвать
   `uninstallKDEShortcuts()` и `uninstallGNOMEWaylandShortcuts()`, ошибки присоединить через
   `errors.Join`.
5. Тексты справки `uninstall` (`for_linux.go:582`, `:585`): указать, что удаляются шорткаты
   GNOME и KDE.
6. Тесты в `cmd/ctlr/`: фейковый объект `org.kde.kglobalaccel` на тестовой шине (по образцу
   `gnome_linux_test.go`) — unregister вызывается только для действия ctlr с непустым сочетанием,
   `.desktop` удаляется, повторный вызов без файлов не возвращает ошибку.
   Для dconf-кода тестовой обвязки в репозитории нет; его проверять вручную (см. ниже).

## Риски

- «Штатное действие KDE» здесь — `Switch keyboard layout to <раскладка>` с тем сочетанием, которое
  есть у него в данной учётной записи. Выпуск KDE с дефолтным `Ctrl+1`/`Ctrl+2` в репозитории не
  подтверждён; рассчитывать на это нельзя. Установщик забирает сочетание только если это действие
  уже держит ровно `Ctrl+N`. Если нет — забирать нечего, и этот пункт неприменим.
- Если install всё же забрал `Ctrl+N` у штатного действия, после uninstall сочетание не работает
  ни там, ни там. Это принятое решение (п. 2); вернуть его можно вручную в Параметрах системы KDE.
- `dconf write` перезаписывает список `custom-keybindings` целиком: менять его только когда ответ
  разобран и из него исключены только пути ctlr.

## Проверка

- `go test ./...`, `gofmt -l cmd/ctlr`, `git diff --check`.
- KDE: `ctlr install` — без вопроса про перезапуск; после `ctlr uninstall`
  `gdbus call --session --dest org.kde.kglobalaccel --object-path /kglobalaccel \
  --method org.kde.KGlobalAccel.shortcut "['ctlr-layout-1.desktop','_launch','ctlr: layout 1','ctlr: layout 1']"`
  возвращает пустой массив, файлы `ctlr-layout-*.desktop` отсутствуют, `Ctrl+1` не вызывает `setLayout`.
- GNOME: после `ctlr uninstall` в списке `custom-keybindings` нет путей `ctlr-layout-N`,
  остальные записи сохранены.
- Повторный `ctlr uninstall` в обоих сеансах проходит без ошибок.
