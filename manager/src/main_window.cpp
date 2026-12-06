#include "main_window.h"

#include <QDateTime>
#include <QFont>
#include <QFormLayout>
#include <QGroupBox>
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
    setMinimumSize(640, 420);
    resize(820, 520);

    buildUi();
    loadSettings();

    connect(checkConnectionButton_, &QPushButton::clicked,
            this, &MainWindow::checkCoreConnection);
    connect(&apiClient_, &CoreApiClient::healthCheckSucceeded,
            this, &MainWindow::showHealth);
    connect(&apiClient_, &CoreApiClient::healthCheckFailed,
            this, &MainWindow::showConnectionFailure);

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

    auto *boundaryNote = new QLabel(
        tr("Manager is a client of the existing Romy Core. Core remains responsible "
           "for configuration, provider operations, model storage and runtime "
           "management; this interface does not run a second backend."),
        centralWidget);
    boundaryNote->setWordWrap(true);

    layout->addWidget(heading);
    layout->addWidget(description);
    layout->addSpacing(12);
    layout->addWidget(connectionGroup);
    layout->addWidget(healthGroup);
    layout->addWidget(boundaryNote);
    layout->addStretch(1);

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

    apiClient_.checkHealth();
}

void MainWindow::showHealth(const QJsonObject &response)
{
    checkConnectionButton_->setEnabled(true);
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
    statusBar()->showMessage(message);
}
