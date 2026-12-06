#include "main_window.h"

#include <QDateTime>
#include <QFont>
#include <QFormLayout>
#include <QGroupBox>
#include <QGridLayout>
#include <QJsonArray>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QPushButton>
#include <QSettings>
#include <QStatusBar>
#include <QTimer>
#include <QVBoxLayout>
#include <QWidget>

MainWindow::MainWindow(QWidget *parent)
    : QMainWindow(parent)
{
    setWindowTitle(tr("Romy Manager"));
    setMinimumSize(720, 560);
    resize(920, 680);

    buildUi();
    loadSettings();

    connect(checkConnectionButton_, &QPushButton::clicked,
            this, &MainWindow::checkCoreConnection);
    connect(&apiClient_, &CoreApiClient::requestSucceeded,
            this, &MainWindow::handleApiResponse);
    connect(&apiClient_, &CoreApiClient::requestFailed,
            this, &MainWindow::handleApiFailure);

    statusBar()->showMessage(tr("Ready"));
    QTimer::singleShot(0, this, &MainWindow::checkCoreConnection);
}

void MainWindow::buildUi()
{
    auto *centralWidget = new QWidget(this);
    auto *layout = new QVBoxLayout(centralWidget);

    auto *heading = new QLabel(tr("Romy Manager"), centralWidget);
    QFont headingFont = heading->font();
    headingFont.setPointSize(headingFont.pointSize() + 5);
    headingFont.setWeight(QFont::DemiBold);
    heading->setFont(headingFont);

    auto *description = new QLabel(
        tr("Configure, operate and maintain the services behind Romy."),
        centralWidget);
    description->setWordWrap(true);

    auto *connectionGroup = new QGroupBox(tr("Romy Core connection"), centralWidget);
    auto *connectionLayout = new QFormLayout(connectionGroup);

    apiBaseUrlEdit_ = new QLineEdit(connectionGroup);
    apiBaseUrlEdit_->setClearButtonEnabled(true);
    apiBaseUrlEdit_->setPlaceholderText(
        QStringLiteral("http://127.0.0.1:8092/api/v1"));
    connectionLayout->addRow(tr("API base URL"), apiBaseUrlEdit_);

    checkConnectionButton_ = new QPushButton(tr("Check connection"), connectionGroup);
    checkConnectionButton_->setDefault(true);
    connectionLayout->addRow(QString(), checkConnectionButton_);

    auto *healthGroup = new QGroupBox(tr("Core status"), centralWidget);
    auto *healthLayout = new QFormLayout(healthGroup);

    connectionStateLabel_ = new QLabel(tr("Not checked"), healthGroup);
    serviceLabel_ = new QLabel(tr("—"), healthGroup);
    apiVersionLabel_ = new QLabel(tr("—"), healthGroup);
    checkedAtLabel_ = new QLabel(tr("—"), healthGroup);

    healthLayout->addRow(tr("Connection"), connectionStateLabel_);
    healthLayout->addRow(tr("Service"), serviceLabel_);
    healthLayout->addRow(tr("API version"), apiVersionLabel_);
    healthLayout->addRow(tr("Last checked"), checkedAtLabel_);

    auto *overviewGroup = new QGroupBox(tr("Overview"), centralWidget);
    auto *overviewLayout = new QGridLayout(overviewGroup);

    auto createSummaryPanel = [overviewGroup, overviewLayout](const QString &title,
                                                               QLabel *&summary,
                                                               int row, int column) {
        auto *panel = new QGroupBox(title, overviewGroup);
        auto *panelLayout = new QVBoxLayout(panel);
        summary = new QLabel(QObject::tr("Waiting for Core connection"), panel);
        summary->setWordWrap(true);
        panelLayout->addWidget(summary);
        overviewLayout->addWidget(panel, row, column);
    };

    createSummaryPanel(tr("Hardware"), hardwareSummaryLabel_, 0, 0);
    createSummaryPanel(tr("Backends"), backendsSummaryLabel_, 0, 1);
    createSummaryPanel(tr("Runtime"), runtimeSummaryLabel_, 1, 0);
    createSummaryPanel(tr("Recent jobs"), jobsSummaryLabel_, 1, 1);

    auto *boundaryNote = new QLabel(
        tr("Manager reads and operates the existing Romy Core through its API. "
           "Core remains responsible for configuration, provider operations, "
           "model storage and runtime management; Manager does not run a second backend."),
        centralWidget);
    boundaryNote->setWordWrap(true);

    layout->addWidget(heading);
    layout->addWidget(description);
    layout->addWidget(connectionGroup);
    layout->addWidget(healthGroup);
    layout->addWidget(overviewGroup, 1);
    layout->addWidget(boundaryNote);

    setCentralWidget(centralWidget);
}

void MainWindow::loadSettings()
{
    QSettings settings;
    settings.beginGroup(QStringLiteral("core"));
    const QString apiBaseUrl = settings.value(
        QStringLiteral("apiBaseUrl"),
        QStringLiteral("http://127.0.0.1:8092/api/v1")).toString();
    settings.endGroup();

    apiBaseUrlEdit_->setText(apiBaseUrl);
}

void MainWindow::saveSettings()
{
    QSettings settings;
    settings.beginGroup(QStringLiteral("core"));
    settings.setValue(QStringLiteral("apiBaseUrl"),
                      apiBaseUrlEdit_->text().trimmed());
    settings.endGroup();
}

void MainWindow::checkCoreConnection()
{
    const QUrl baseUrl(apiBaseUrlEdit_->text().trimmed());
    const QString scheme = baseUrl.scheme().toLower();

    if (!baseUrl.isValid()
        || baseUrl.host().isEmpty()
        || (scheme != QStringLiteral("http") && scheme != QStringLiteral("https"))) {
        showConnectionFailure(
            tr("Enter a valid HTTP or HTTPS Core API base URL."));
        return;
    }

    saveSettings();
    apiClient_.setBaseUrl(baseUrl);

    checkConnectionButton_->setEnabled(false);
    connectionStateLabel_->setText(tr("Checking…"));
    serviceLabel_->setText(tr("—"));
    apiVersionLabel_->setText(tr("—"));
    checkedAtLabel_->setText(tr("—"));
    statusBar()->showMessage(tr("Checking Romy Core…"));

    hardwareSummaryLabel_->setText(tr("Loading…"));
    backendsSummaryLabel_->setText(tr("Loading…"));
    runtimeSummaryLabel_->setText(tr("Loading…"));
    jobsSummaryLabel_->setText(tr("Loading…"));

    apiClient_.getJson(QStringLiteral("health"));
}

void MainWindow::refreshOverview()
{
    hardwareSummaryLabel_->setText(tr("Loading…"));
    backendsSummaryLabel_->setText(tr("Loading…"));
    runtimeSummaryLabel_->setText(tr("Loading…"));
    jobsSummaryLabel_->setText(tr("Loading…"));

    apiClient_.getJson(QStringLiteral("system/hardware"));
    apiClient_.getJson(QStringLiteral("backends"));
    apiClient_.getJson(QStringLiteral("runtime"));
    apiClient_.getJson(QStringLiteral("jobs"));
}

void MainWindow::handleApiResponse(const QString &endpoint,
                                   const QJsonObject &response)
{
    if (endpoint == QStringLiteral("health")) {
        checkConnectionButton_->setEnabled(true);
        if (response.value(QStringLiteral("service")).toString()
            != QStringLiteral("romy-core")) {
            showConnectionFailure(
                tr("The endpoint responded, but it is not the Romy Core service."));
            return;
        }
        showHealth(response);
        refreshOverview();
        return;
    }

    if (endpoint == QStringLiteral("system/hardware")) {
        const QJsonObject hardware = response.value(QStringLiteral("hardware")).toObject();
        const QJsonObject cpu = hardware.value(QStringLiteral("cpu")).toObject();
        const QJsonObject memory = hardware.value(QStringLiteral("memory")).toObject();
        const int gpuCount = hardware.value(QStringLiteral("gpus")).toArray().size();
        const QString cpuModel = cpu.value(QStringLiteral("model")).toString(
            cpu.value(QStringLiteral("architecture")).toString(tr("CPU details unavailable")));
        const int logicalCpus = cpu.value(QStringLiteral("logical_cpus")).toInt();
        const double memoryGiB = memory.value(QStringLiteral("total_bytes")).toDouble()
            / (1024.0 * 1024.0 * 1024.0);

        hardwareSummaryLabel_->setText(
            tr("%1\n%2 logical CPUs · %3 GPU entries\n%4 GiB system memory")
                .arg(cpuModel)
                .arg(logicalCpus)
                .arg(gpuCount)
                .arg(memoryGiB, 0, 'f', 1));
        return;
    }

    if (endpoint == QStringLiteral("backends")) {
        const QJsonArray backends = response.value(QStringLiteral("backends")).toArray();
        int enabled = 0;
        for (const QJsonValue &value : backends) {
            if (value.toObject().value(QStringLiteral("enabled")).toBool()) {
                ++enabled;
            }
        }
        backendsSummaryLabel_->setText(
            tr("%1 configured · %2 enabled").arg(backends.size()).arg(enabled));
        return;
    }

    if (endpoint == QStringLiteral("runtime")) {
        const QJsonObject runtime = response.value(QStringLiteral("runtime")).toObject();
        const QJsonArray providers = runtime.value(QStringLiteral("providers")).toArray();
        int managed = 0;
        int external = 0;
        for (const QJsonValue &value : providers) {
            const QString management = value.toObject()
                                           .value(QStringLiteral("management")).toString();
            if (management == QStringLiteral("managed")) {
                ++managed;
            } else if (management == QStringLiteral("external")) {
                ++external;
            }
        }
        runtimeSummaryLabel_->setText(
            tr("Mode: %1\n%2 managed · %3 external runtime registrations")
                .arg(runtime.value(QStringLiteral("mode")).toString(tr("unknown")))
                .arg(managed)
                .arg(external));
        return;
    }

    if (endpoint == QStringLiteral("jobs")) {
        const QJsonArray jobs = response.value(QStringLiteral("jobs")).toArray();
        int active = 0;
        int failed = 0;
        for (const QJsonValue &value : jobs) {
            const QString status = value.toObject()
                                       .value(QStringLiteral("status")).toString();
            if (status == QStringLiteral("queued")
                || status == QStringLiteral("running")
                || status == QStringLiteral("cancelling")) {
                ++active;
            } else if (status == QStringLiteral("failed")) {
                ++failed;
            }
        }
        jobsSummaryLabel_->setText(
            tr("%1 recent entries · %2 active · %3 failed")
                .arg(jobs.size())
                .arg(active)
                .arg(failed));
    }
}

void MainWindow::handleApiFailure(const QString &endpoint, const QString &message)
{
    if (endpoint == QStringLiteral("health")) {
        showConnectionFailure(message);
        return;
    }

    const QString unavailable = tr("Unavailable: %1").arg(message);
    if (endpoint == QStringLiteral("system/hardware")) {
        hardwareSummaryLabel_->setText(unavailable);
    } else if (endpoint == QStringLiteral("backends")) {
        backendsSummaryLabel_->setText(unavailable);
    } else if (endpoint == QStringLiteral("runtime")) {
        runtimeSummaryLabel_->setText(unavailable);
    } else if (endpoint == QStringLiteral("jobs")) {
        jobsSummaryLabel_->setText(unavailable);
    }
}

void MainWindow::showHealth(const QJsonObject &response)
{
    connectionStateLabel_->setText(tr("Connected"));
    serviceLabel_->setText(response.value(QStringLiteral("service")).toString());

    const int apiVersion = response.value(QStringLiteral("api_version")).toInt();
    apiVersionLabel_->setText(QStringLiteral("v%1").arg(apiVersion));

    const QString timestamp = response.value(QStringLiteral("time")).toString();
    QDateTime checkedAt = QDateTime::fromString(timestamp, Qt::ISODateWithMs);
    if (!checkedAt.isValid()) {
        checkedAt = QDateTime::fromString(timestamp, Qt::ISODate);
    }

    checkedAtLabel_->setText(checkedAt.isValid()
        ? checkedAt.toLocalTime().toString(Qt::ISODate)
        : timestamp);
    statusBar()->showMessage(tr("Connected to Romy Core"), 5000);
}

void MainWindow::showConnectionFailure(const QString &message)
{
    checkConnectionButton_->setEnabled(true);
    connectionStateLabel_->setText(tr("Unavailable"));
    serviceLabel_->setText(tr("—"));
    apiVersionLabel_->setText(tr("—"));
    checkedAtLabel_->setText(tr("—"));
    hardwareSummaryLabel_->setText(tr("Not available"));
    backendsSummaryLabel_->setText(tr("Not available"));
    runtimeSummaryLabel_->setText(tr("Not available"));
    jobsSummaryLabel_->setText(tr("Not available"));
    statusBar()->showMessage(message);
}
