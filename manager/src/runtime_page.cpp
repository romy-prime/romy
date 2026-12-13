#include "runtime_page.h"

#include <QCheckBox>
#include <QComboBox>
#include <QDateTime>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFileDialog>
#include <QFormLayout>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QLocale>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QSplitter>
#include <QTableWidget>
#include <QTableWidgetItem>
#include <QUrl>
#include <QVBoxLayout>

namespace {

QTableWidgetItem *readOnlyCell(const QString &value)
{
    auto *item = new QTableWidgetItem(value);
    item->setFlags(item->flags() & ~Qt::ItemIsEditable);
    return item;
}

QString joinedArguments(const QJsonArray &arguments)
{
    QStringList values;
    for (const QJsonValue &value : arguments) {
        values.append(value.toString());
    }
    return values.join(QLatin1Char('\n'));
}

QString environmentText(const QJsonObject &environment)
{
    QStringList values;
    for (auto it = environment.begin(); it != environment.end(); ++it) {
        values.append(it.key() + QLatin1Char('=') + it.value().toString());
    }
    return values.join(QLatin1Char('\n'));
}

QString encodedPathSegment(const QString &value)
{
    return QString::fromLatin1(QUrl::toPercentEncoding(value));
}

} // namespace

RuntimePage::RuntimePage(CoreApiClient *api, QWidget *parent)
    : QWidget(parent), api_(api)
{
    auto *layout = new QVBoxLayout(this);
    layout->setContentsMargins(8, 8, 8, 8);
    layout->setSpacing(8);

    auto *headerRow = new QHBoxLayout;
    modeLabel_ = new QLabel(tr("Runtime mode: not loaded"), this);
    modeLabel_->setObjectName(QStringLiteral("pageSubtitle"));
    modeLabel_->setWordWrap(true);
    headerRow->addWidget(modeLabel_, 1);
    layout->addLayout(headerRow);

    auto *splitter = new QSplitter(Qt::Vertical, this);
    splitter->setChildrenCollapsible(true);
    splitter->setHandleWidth(9);

    auto *topPane = new QWidget(splitter);
    auto *topLayout = new QVBoxLayout(topPane);
    topLayout->setContentsMargins(0, 0, 0, 0);
    topLayout->setSpacing(6);

    table_ = new QTableWidget(topPane);
    table_->setColumnCount(9);
    table_->setHorizontalHeaderLabels({
        tr("Backend"), tr("Provider"), tr("Ownership"), tr("State"), tr("PID"),
        tr("Endpoint"), tr("Executable"), tr("Auto-start"), tr("Log path")
    });
    table_->setSelectionBehavior(QAbstractItemView::SelectRows);
    table_->setSelectionMode(QAbstractItemView::SingleSelection);
    table_->setEditTriggers(QAbstractItemView::NoEditTriggers);
    table_->setAlternatingRowColors(true);
    table_->verticalHeader()->setVisible(false);
    table_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);
    table_->horizontalHeader()->setSectionResizeMode(6, QHeaderView::Stretch);
    table_->horizontalHeader()->setSectionResizeMode(7, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(8, QHeaderView::Stretch);
    topLayout->addWidget(table_, 1);

    auto *actions = new QHBoxLayout;
    registerButton_ = new QPushButton(tr("Register…"), topPane);
    startButton_ = new QPushButton(tr("Start"), topPane);
    stopButton_ = new QPushButton(tr("Stop"), topPane);
    stopButton_->setObjectName(QStringLiteral("dangerBtn"));
    editButton_ = new QPushButton(tr("Edit…"), topPane);
    removeButton_ = new QPushButton(tr("Remove…"), topPane);
    removeButton_->setObjectName(QStringLiteral("dangerBtn"));
    auto *refreshButton = new QPushButton(tr("Refresh"), topPane);
    actions->addWidget(registerButton_);
    actions->addWidget(startButton_);
    actions->addWidget(stopButton_);
    actions->addWidget(editButton_);
    actions->addWidget(removeButton_);
    actions->addStretch(1);
    actions->addWidget(refreshButton);
    topLayout->addLayout(actions);

    details_ = new QPlainTextEdit(splitter);
    details_->setReadOnly(true);
    details_->setPlaceholderText(tr("Select a runtime to inspect its process status and saved configuration."));
    details_->setMaximumBlockCount(300);
    details_->setMinimumHeight(110);

    splitter->addWidget(topPane);
    splitter->addWidget(details_);
    splitter->setStretchFactor(0, 3);
    splitter->setStretchFactor(1, 2);
    splitter->setSizes({360, 180});
    layout->addWidget(splitter, 1);

    statusLabel_ = new QLabel(tr("Runtime information has not been loaded."), this);
    statusLabel_->setObjectName(QStringLiteral("pageSubtitle"));
    statusLabel_->setWordWrap(true);
    layout->addWidget(statusLabel_);

    connect(refreshButton, &QPushButton::clicked, this, &RuntimePage::refresh);
    connect(registerButton_, &QPushButton::clicked, this, &RuntimePage::registerSelectedRuntime);
    connect(startButton_, &QPushButton::clicked, this, &RuntimePage::startSelected);
    connect(stopButton_, &QPushButton::clicked, this, &RuntimePage::stopSelected);
    connect(editButton_, &QPushButton::clicked, this, &RuntimePage::editSelectedRegistration);
    connect(removeButton_, &QPushButton::clicked, this, &RuntimePage::removeSelectedRegistration);
    connect(table_, &QTableWidget::itemSelectionChanged, this, [this]() {
        updateActions();
        showSelectedDetails();
    });
    connect(api_, &CoreApiClient::requestSucceeded,
            this, &RuntimePage::handleResponse);
    connect(api_, &CoreApiClient::requestFailed,
            this, &RuntimePage::handleFailure);

    updateActions();
}

void RuntimePage::refresh()
{
    haveStatus_ = false;
    haveSettings_ = false;
    statusLabel_->setText(tr("Loading runtime status and saved registrations…"));
    api_->getJson(QStringLiteral("runtime"));
    api_->getJson(QStringLiteral("runtime/settings"));
    api_->getJson(QStringLiteral("settings/model-storage/gguf"));
}

void RuntimePage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint == QStringLiteral("settings/model-storage/gguf")) {
        const QJsonObject gguf = response.value(QStringLiteral("gguf")).toObject();
        ggufModels_ = gguf.value(QStringLiteral("models")).toArray();
        suggestedGgufDir_ = gguf.value(QStringLiteral("suggested_directory")).toString();
        showSelectedDetails();
        return;
    }

    if (endpoint == QStringLiteral("runtime")) {
        runtimeStatus_ = response.value(QStringLiteral("runtime")).toObject();
        haveStatus_ = true;
        populate();
        return;
    }

    if (endpoint == QStringLiteral("runtime/settings")) {
        runtimeSettings_ = response.value(QStringLiteral("settings")).toObject();
        haveSettings_ = true;
        populate();
        return;
    }

    if (endpoint == QStringLiteral("runtime/providers")
        || endpoint.startsWith(QStringLiteral("runtime/providers/"))) {
        statusLabel_->setText(tr("Core accepted the runtime operation. Refreshing status…"));
        refresh();
    }
}

void RuntimePage::handleFailure(const QString &endpoint, const QString &message)
{
    if (endpoint == QStringLiteral("runtime")
        || endpoint == QStringLiteral("runtime/settings")) {
        statusLabel_->setText(tr("Could not load runtime information: %1").arg(message));
        return;
    }

    if (endpoint == QStringLiteral("runtime/providers")
        || endpoint.startsWith(QStringLiteral("runtime/providers/"))) {
        statusLabel_->setText(tr("Runtime operation failed: %1").arg(message));
        QMessageBox::warning(this, tr("Runtime operation failed"), message);
        refresh();
    }
}

void RuntimePage::populate()
{
    if (!haveStatus_ || !haveSettings_) {
        return;
    }

    const QString mode = runtimeStatus_.value(QStringLiteral("mode")).toString(
        runtimeSettings_.value(QStringLiteral("mode")).toString(tr("unknown")));
    const QJsonObject identity = runtimeStatus_.value(QStringLiteral("identity")).toObject();
    QString identityText = identity.value(QStringLiteral("username")).toString();
    const QString uid = identity.value(QStringLiteral("uid")).toString();
    if (!uid.isEmpty()) {
        identityText += tr(" (UID %1)").arg(uid);
    }
    modeLabel_->setText(identityText.isEmpty()
        ? tr("Runtime mode: %1").arg(mode)
        : tr("Runtime mode: %1 · Core identity: %2").arg(mode, identityText));

    const QJsonArray statuses = runtimeStatus_.value(QStringLiteral("providers")).toArray();
    const QJsonArray registrations = runtimeSettings_.value(QStringLiteral("providers")).toArray();
    table_->setRowCount(0);

    for (const QJsonValue &statusValue : statuses) {
        const QJsonObject status = statusValue.toObject();
        const QString backendId = status.value(QStringLiteral("backend_id")).toString();
        QJsonObject registration;
        for (const QJsonValue &registrationValue : registrations) {
            const QJsonObject candidate = registrationValue.toObject();
            if (candidate.value(QStringLiteral("backend_id")).toString() == backendId) {
                registration = candidate;
                break;
            }
        }

        const QString management = status.value(QStringLiteral("management")).toString(
            registration.value(QStringLiteral("management")).toString(QStringLiteral("external")));
        const QString state = status.value(QStringLiteral("state")).toString(tr("unknown"));
        const QString executable = management == QStringLiteral("managed")
            ? registration.value(QStringLiteral("executable")).toString(tr("Not configured"))
            : tr("Not available");
        const QString logPath = status.value(QStringLiteral("log_path")).toString(
            registration.value(QStringLiteral("log_path")).toString());
        const int row = table_->rowCount();
        table_->insertRow(row);

        const QString displayLabel = status.value(QStringLiteral("display_label")).toString(
            status.value(QStringLiteral("name")).toString(backendId));
        auto *backendCell = readOnlyCell(displayLabel);
        backendCell->setData(Qt::UserRole, backendId);
        backendCell->setData(Qt::UserRole + 1, management);
        backendCell->setData(Qt::UserRole + 2, state);
        table_->setItem(row, 0, backendCell);
        table_->setItem(row, 1, readOnlyCell(status.value(QStringLiteral("provider")).toString()));
        table_->setItem(row, 2, readOnlyCell(management == QStringLiteral("managed")
            ? tr("Romy-managed") : tr("External — read only")));
        table_->setItem(row, 3, readOnlyCell(state));
        const int pid = status.value(QStringLiteral("pid")).toInt();
        table_->setItem(row, 4, readOnlyCell(pid > 0 ? QString::number(pid) : QStringLiteral("—")));
        table_->setItem(row, 5, readOnlyCell(status.value(QStringLiteral("base_url")).toString()));
        table_->setItem(row, 6, readOnlyCell(executable));
        table_->setItem(row, 7, readOnlyCell(
            registration.value(QStringLiteral("auto_start")).toBool() ? tr("Yes") : tr("No")));
        table_->setItem(row, 8, readOnlyCell(
            logPath.isEmpty() ? (management == QStringLiteral("managed")
                ? tr("Default / not reported") : tr("Not inspected")) : logPath));

        if (management != QStringLiteral("managed")) {
            table_->item(row, 2)->setToolTip(
                tr("External service. Romy does not inspect, start, stop or remove it."));
        }
    }

    statusLabel_->setText(tr("%1 backend runtime records loaded. External entries have no lifecycle actions.")
        .arg(statuses.size()));
    if (table_->rowCount() > 0 && table_->currentRow() < 0) {
        table_->selectRow(0);
    } else {
        updateActions();
        showSelectedDetails();
    }
}

QString RuntimePage::selectedBackendId() const
{
    const int row = table_->currentRow();
    if (row < 0 || !table_->item(row, 0)) {
        return {};
    }
    return table_->item(row, 0)->data(Qt::UserRole).toString();
}

QJsonObject RuntimePage::selectedStatus() const
{
    const QString backendId = selectedBackendId();
    for (const QJsonValue &value : runtimeStatus_.value(QStringLiteral("providers")).toArray()) {
        const QJsonObject status = value.toObject();
        if (status.value(QStringLiteral("backend_id")).toString() == backendId) {
            return status;
        }
    }
    return {};
}

QJsonObject RuntimePage::selectedRegistration() const
{
    const QString backendId = selectedBackendId();
    for (const QJsonValue &value : runtimeSettings_.value(QStringLiteral("providers")).toArray()) {
        const QJsonObject registration = value.toObject();
        if (registration.value(QStringLiteral("backend_id")).toString() == backendId) {
            return registration;
        }
    }
    return {};
}

void RuntimePage::updateActions()
{
    const int row = table_ ? table_->currentRow() : -1;
    const bool selected = row >= 0 && table_->item(row, 0);
    const QString management = selected
        ? table_->item(row, 0)->data(Qt::UserRole + 1).toString() : QString();
    const QString state = selected
        ? table_->item(row, 0)->data(Qt::UserRole + 2).toString() : QString();
    const QJsonObject registration = selectedRegistration();
    const QString provider = selectedStatus().value(QStringLiteral("provider")).toString();
    const bool supportsManaged = provider == QStringLiteral("ollama")
        || provider == QStringLiteral("llama.cpp")
        || provider == QStringLiteral("comfyui");
    const bool registrationManaged = selected
        && registration.value(QStringLiteral("management")).toString()
            == QStringLiteral("managed");
    const bool managed = selected && management == QStringLiteral("managed")
        && registrationManaged;
    const bool busy = state == QStringLiteral("running") || state == QStringLiteral("starting");

    registerButton_->setEnabled(selected && supportsManaged && registration.isEmpty() && !busy);
    startButton_->setEnabled(managed && !busy);
    stopButton_->setEnabled(managed && state == QStringLiteral("running"));
    editButton_->setEnabled(managed && !busy && !registration.isEmpty());
    removeButton_->setEnabled(managed && !busy && !registration.isEmpty());
}

void RuntimePage::showSelectedDetails()
{
    const QJsonObject status = selectedStatus();
    const QJsonObject registration = selectedRegistration();
    if (status.isEmpty()) {
        details_->clear();
        return;
    }

    QStringList lines;
    lines << tr("Backend: %1").arg(status.value(QStringLiteral("backend_id")).toString());
    lines << tr("State: %1").arg(status.value(QStringLiteral("state")).toString());
    const QString detail = status.value(QStringLiteral("detail")).toString();
    if (!detail.isEmpty()) {
        lines << tr("Core detail: %1").arg(detail);
    }
    const QString startedAt = status.value(QStringLiteral("started_at")).toString();
    if (!startedAt.isEmpty()) {
        const QDateTime started = QDateTime::fromString(startedAt, Qt::ISODateWithMs);
        if (!started.isValid() || started.date().year() <= 1) {
            lines << tr("Started: Never (not started in this Core session)");
        } else {
            lines << tr("Started: %1").arg(QLocale().toString(started.toLocalTime(), QLocale::LongFormat));
        }
    }
    if (!registration.isEmpty()
        && registration.value(QStringLiteral("management")).toString() == QStringLiteral("managed")) {
        lines << QString();
        lines << tr("Saved managed-runtime registration:");
        lines << tr("Executable: %1").arg(registration.value(QStringLiteral("executable")).toString());
        lines << tr("Working directory: %1").arg(
            registration.value(QStringLiteral("working_directory")).toString(tr("Not set")));
        lines << tr("Log path: %1").arg(
            registration.value(QStringLiteral("log_path")).toString(tr("Core default")));
        lines << tr("Auto-start: %1").arg(
            registration.value(QStringLiteral("auto_start")).toBool() ? tr("Yes") : tr("No"));
        lines << tr("Arguments:");
        const QString args = joinedArguments(registration.value(QStringLiteral("args")).toArray());
        lines << (args.isEmpty() ? tr("(provider default arguments)") : args);
        lines << tr("Environment overrides (allowlisted by Core):");
        const QString environment = environmentText(
            registration.value(QStringLiteral("environment")).toObject());
        lines << (environment.isEmpty() ? tr("(none)") : environment);
    } else {
        lines << QString();
        lines << tr("No Romy-managed runtime registration. This entry is external/read-only.");
    }
    if (status.value(QStringLiteral("provider")).toString() == QStringLiteral("llama.cpp")
        && !suggestedGgufDir_.isEmpty()) {
        lines << QString();
        lines << tr("Managed llama.cpp GGUF store: %1 (%2 file(s) found)")
                     .arg(suggestedGgufDir_)
                     .arg(ggufModels_.size());
    }
    details_->setPlainText(lines.join(QLatin1Char('\n')));
}

void RuntimePage::startSelected()
{
    const QJsonObject status = selectedStatus();
    const QString backendId = selectedBackendId();
    if (backendId.isEmpty() || status.value(QStringLiteral("management")).toString()
            != QStringLiteral("managed")
        || selectedRegistration().value(QStringLiteral("management")).toString()
            != QStringLiteral("managed")) {
        return;
    }

    const QString name = status.value(QStringLiteral("name")).toString(backendId);
    const auto answer = QMessageBox::warning(
        this, tr("Start managed runtime"),
        tr("Ask Romy Core to start '%1' (%2)?\n\n"
           "Core launches only the executable in this managed registration and waits "
           "for the configured endpoint to become ready. If the endpoint is already "
           "responding, Core refuses to adopt or stop that existing process.")
            .arg(name, backendId),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) {
        return;
    }
    statusLabel_->setText(tr("Requesting managed runtime start…"));
    api_->postJson(QStringLiteral("runtime/providers/") + encodedPathSegment(backendId)
                       + QStringLiteral("/start"), {});
}

void RuntimePage::stopSelected()
{
    const QJsonObject status = selectedStatus();
    const QString backendId = selectedBackendId();
    if (backendId.isEmpty() || status.value(QStringLiteral("management")).toString()
            != QStringLiteral("managed")
        || selectedRegistration().value(QStringLiteral("management")).toString()
            != QStringLiteral("managed")
        || status.value(QStringLiteral("state")).toString() != QStringLiteral("running")) {
        return;
    }

    const auto answer = QMessageBox::warning(
        this, tr("Stop managed runtime"),
        tr("Ask Romy Core to stop its managed process for '%1'?\n\n"
           "Clients using this provider endpoint will lose access until it is started again. "
           "Core signals only the process it launched; it never signals an external process.")
            .arg(backendId),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) {
        return;
    }
    statusLabel_->setText(tr("Requesting managed runtime stop…"));
    api_->postJson(QStringLiteral("runtime/providers/") + encodedPathSegment(backendId)
                       + QStringLiteral("/stop"), {});
}

void RuntimePage::registerSelectedRuntime()
{
    openRegistrationDialog(true);
}

void RuntimePage::editSelectedRegistration()
{
    openRegistrationDialog(false);
}

void RuntimePage::openRegistrationDialog(bool createNew)
{
    const QString backendId = selectedBackendId();
    const QJsonObject status = selectedStatus();
    const QJsonObject registration = selectedRegistration();
    const QString provider = status.value(QStringLiteral("provider")).toString();
    const bool isLlamaCpp = provider == QStringLiteral("llama.cpp");
    const bool isComfyUI = provider == QStringLiteral("comfyui");
    if (backendId.isEmpty()
        || status.value(QStringLiteral("state")).toString() == QStringLiteral("running")
        || status.value(QStringLiteral("state")).toString() == QStringLiteral("starting")) {
        return;
    }
    if (createNew) {
        if (!registration.isEmpty()
            || (provider != QStringLiteral("ollama") && !isLlamaCpp && !isComfyUI)) {
            return;
        }
    } else {
        if (status.value(QStringLiteral("management")).toString() != QStringLiteral("managed")
            || registration.value(QStringLiteral("management")).toString() != QStringLiteral("managed")) {
            return;
        }
    }

    QDialog dialog(this);
    dialog.setWindowTitle(createNew
        ? tr("Register managed runtime — %1 (%2)").arg(backendId, provider)
        : tr("Edit managed runtime — %1 (%2)").arg(backendId, provider));
    dialog.setMinimumWidth(640);
    auto *form = new QFormLayout(&dialog);

    const QString defaultExecutable = isLlamaCpp ? QStringLiteral("llama-server")
                                                 : (isComfyUI ? QStringLiteral("python3")
                                                              : QStringLiteral("ollama"));
    auto *executableEdit = new QLineEdit(
        createNew ? defaultExecutable
                  : registration.value(QStringLiteral("executable")).toString(),
        &dialog);
    auto *workingDirectoryEdit = new QLineEdit(
        registration.value(QStringLiteral("working_directory")).toString(), &dialog);
    auto *logPathEdit = new QLineEdit(
        registration.value(QStringLiteral("log_path")).toString(), &dialog);
    auto *argsEdit = new QPlainTextEdit(&dialog);
    argsEdit->setPlaceholderText(isLlamaCpp
        ? tr("One argument per line (for example:\n-m\n/path/to/model.gguf\n--ctx-size\n8192\n-ngl\n99)\n"
             "Core binds --host and --port automatically from the backend Base URL.")
        : (isComfyUI
            ? tr("One argument per line (for example:\nmain.py\n--output-directory\n/path/to/outputs)\n"
                 "Core binds --listen and --port automatically from the backend Base URL.")
            : tr("One argument per line. Leave empty for the provider default (serve).")));
    if (createNew) {
        if (isComfyUI) {
            argsEdit->setPlainText(QStringLiteral("main.py"));
        } else if (!isLlamaCpp) {
            argsEdit->setPlainText(QStringLiteral("serve"));
        }
    } else {
        argsEdit->setPlainText(joinedArguments(registration.value(QStringLiteral("args")).toArray()));
    }

    if (isLlamaCpp) {
        auto *ggufRow = new QWidget(&dialog);
        auto *ggufLayout = new QHBoxLayout(ggufRow);
        ggufLayout->setContentsMargins(0, 0, 0, 0);
        auto *ggufCombo = new QComboBox(ggufRow);
        ggufCombo->addItem(tr("Select managed GGUF model…"), QString());
        for (const QJsonValue &val : ggufModels_) {
            const QJsonObject item = val.toObject();
            if (!item.value(QStringLiteral("launchable")).toBool()) {
                continue;
            }
            const QString path = item.value(QStringLiteral("path")).toString();
            const QString file = item.value(QStringLiteral("filename")).toString(path);
            const QJsonObject meta = item.value(QStringLiteral("metadata")).toObject();
            QStringList tags;
            if (!meta.value(QStringLiteral("architecture")).toString().isEmpty()) {
                tags << meta.value(QStringLiteral("architecture")).toString();
            }
            if (!meta.value(QStringLiteral("quantization")).toString().isEmpty()) {
                tags << meta.value(QStringLiteral("quantization")).toString();
            }
            const QString label = tags.isEmpty() ? file
                                                 : tr("%1 (%2)").arg(file, tags.join(QStringLiteral(" · ")));
            ggufCombo->addItem(label, path);
        }
        auto *browseGgufButton = new QPushButton(tr("Browse GGUF…"), ggufRow);
        ggufLayout->addWidget(ggufCombo, 1);
        ggufLayout->addWidget(browseGgufButton);
        form->addRow(tr("GGUF model file"), ggufRow);

        auto applyModelPath = [argsEdit](const QString &modelPath) {
            if (modelPath.isEmpty()) {
                return;
            }
            QStringList lines = argsEdit->toPlainText().split(QLatin1Char('\n'));
            QStringList cleaned;
            for (int i = 0; i < lines.size(); ++i) {
                const QString trimmed = lines.at(i).trimmed();
                if (trimmed.isEmpty()) {
                    continue;
                }
                if (trimmed == QStringLiteral("-m") || trimmed == QStringLiteral("--model")) {
                    ++i; // skip old value line
                    continue;
                }
                if (trimmed.startsWith(QStringLiteral("-m="))
                    || trimmed.startsWith(QStringLiteral("--model="))) {
                    continue;
                }
                cleaned.append(trimmed);
            }
            cleaned.prepend(modelPath);
            cleaned.prepend(QStringLiteral("-m"));
            argsEdit->setPlainText(cleaned.join(QLatin1Char('\n')));
        };

        connect(ggufCombo, &QComboBox::currentIndexChanged, &dialog, [ggufCombo, applyModelPath](int idx) {
            if (idx > 0) {
                applyModelPath(ggufCombo->itemData(idx).toString());
            }
        });
        connect(browseGgufButton, &QPushButton::clicked, &dialog, [this, &dialog, applyModelPath]() {
            const QString chosen = QFileDialog::getOpenFileName(
                &dialog,
                tr("Select GGUF model file"),
                suggestedGgufDir_,
                tr("GGUF models (*.gguf);;All files (*)"));
            if (!chosen.isEmpty()) {
                applyModelPath(chosen);
            }
        });
    }

    auto *environmentEdit = new QPlainTextEdit(&dialog);
    environmentEdit->setPlaceholderText(tr("KEY=VALUE, one override per line. Core enforces its environment allowlist."));
    environmentEdit->setPlainText(environmentText(
        registration.value(QStringLiteral("environment")).toObject()));
    auto *autoStartCheck = new QCheckBox(tr("Start this runtime when Romy Core starts"), &dialog);
    autoStartCheck->setChecked(registration.value(QStringLiteral("auto_start")).toBool());

    auto *note = new QLabel(
        isLlamaCpp
            ? tr("Core launches llama-server directly as an owned child process, binds "
                 "--host and --port from the backend Base URL, verifies the port is "
                 "unoccupied without probing external services, and waits for /health HTTP 200.")
            : (isComfyUI
                ? tr("Core launches ComfyUI directly as an owned child process, binds "
                     "--listen and --port from the backend Base URL, verifies the port is "
                     "unoccupied without probing external services, and waits for /system_stats HTTP 200.")
                : tr("Core validates the executable, endpoint, process identity and "
                     "environment allowlist. Stop the runtime before changing its registration.")),
        &dialog);
    note->setWordWrap(true);

    form->addRow(tr("Executable"), executableEdit);
    form->addRow(tr("Working directory"), workingDirectoryEdit);
    form->addRow(tr("Log file"), logPathEdit);
    form->addRow(tr("Arguments (one per line)"), argsEdit);
    form->addRow(tr("Environment overrides"), environmentEdit);
    form->addRow(QString(), autoStartCheck);
    form->addRow(note);

    auto *buttons = new QDialogButtonBox(
        QDialogButtonBox::Save | QDialogButtonBox::Cancel, &dialog);
    form->addRow(buttons);
    connect(buttons, &QDialogButtonBox::accepted, &dialog, &QDialog::accept);
    connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);

    if (dialog.exec() != QDialog::Accepted) {
        return;
    }

    const QString executable = executableEdit->text().trimmed();
    if (executable.isEmpty()) {
        QMessageBox::warning(this, tr("Executable required"),
                             tr("A managed runtime must have an executable path or name."));
        return;
    }

    QJsonArray arguments;
    const QStringList argumentLines = argsEdit->toPlainText().split(QLatin1Char('\n'));
    for (const QString &line : argumentLines) {
        if (!line.trimmed().isEmpty()) {
            arguments.append(line);
        }
    }

    QJsonObject environment;
    const QStringList environmentLines = environmentEdit->toPlainText().split(QLatin1Char('\n'));
    for (const QString &line : environmentLines) {
        const QString trimmed = line.trimmed();
        if (trimmed.isEmpty()) {
            continue;
        }
        const int separator = trimmed.indexOf(QLatin1Char('='));
        if (separator <= 0) {
            QMessageBox::warning(this, tr("Invalid environment override"),
                                 tr("Each environment line must use KEY=VALUE syntax."));
            return;
        }
        const QString key = trimmed.left(separator).trimmed();
        const QString value = trimmed.mid(separator + 1);
        if (key.isEmpty()) {
            QMessageBox::warning(this, tr("Invalid environment override"),
                                 tr("Environment variable names cannot be empty."));
            return;
        }
        environment.insert(key, value);
    }

    const QJsonObject body{
        {QStringLiteral("backend_id"), backendId},
        {QStringLiteral("management"), QStringLiteral("managed")},
        {QStringLiteral("executable"), executable},
        {QStringLiteral("args"), arguments},
        {QStringLiteral("environment"), environment},
        {QStringLiteral("working_directory"), workingDirectoryEdit->text().trimmed()},
        {QStringLiteral("log_path"), logPathEdit->text().trimmed()},
        {QStringLiteral("auto_start"), autoStartCheck->isChecked()}
    };
    statusLabel_->setText(tr("Saving managed runtime registration through Core…"));
    api_->postJson(QStringLiteral("runtime/providers"), body);
}

void RuntimePage::removeSelectedRegistration()
{
    const QString backendId = selectedBackendId();
    const QJsonObject status = selectedStatus();
    if (backendId.isEmpty()
        || status.value(QStringLiteral("management")).toString() != QStringLiteral("managed")
        || status.value(QStringLiteral("state")).toString() == QStringLiteral("running")
        || status.value(QStringLiteral("state")).toString() == QStringLiteral("starting")
        || selectedRegistration().value(QStringLiteral("management")).toString()
            != QStringLiteral("managed")) {
        return;
    }

    const auto answer = QMessageBox::warning(
        this, tr("Remove managed runtime registration"),
        tr("Remove Romy's runtime registration for '%1'?\n\n"
           "This does not delete the backend record, models, model files or provider "
           "executable. The backend will become an external awareness-only entry and "
           "Romy will no longer offer lifecycle controls for it.")
            .arg(backendId),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) {
        return;
    }
    statusLabel_->setText(tr("Removing runtime registration through Core…"));
    api_->deleteJson(QStringLiteral("runtime/providers/") + encodedPathSegment(backendId));
}
