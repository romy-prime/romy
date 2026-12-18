#pragma once

#include "core_api_client.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QStringList>
#include <QWidget>

class QCheckBox;
class QGridLayout;
class QLabel;
class QLineEdit;
class QPlainTextEdit;
class QPushButton;
class QToolButton;
class QVBoxLayout;
class QWidget;

class ConnectionsPage final : public QWidget
{
public:
    explicit ConnectionsPage(CoreApiClient *api, QWidget *parent = nullptr);
    void refresh();

private:
    void showWireGuard(const QJsonObject &response);
    void showHub(const QJsonObject &response);
    void showCredentials(const QJsonObject &response);
    void showFailure(const QString &endpoint, const QString &message);

    void importWireGuardConfigs();
    void queueWireGuardFiles(const QStringList &paths);
    void clearQueuedFiles();
    void stageWireGuardConfigs();
    void connectOutboundPool();
    void addCredentialDialog();
    void connectInterface(const QString &name, QPushButton *button);
    void teardownInterface(const QString &name);
    void toggleDiagnostics();
    void pollStagedRoutes(int remaining);

    CoreApiClient *api_ = nullptr;

    QLabel *statusLabel_ = nullptr;
    QLabel *poolBadge_ = nullptr;
    QLabel *autoSyncBadge_ = nullptr;
    QLabel *routerSummaryLabel_ = nullptr;
    QLabel *adminSummaryLabel_ = nullptr;
    QLabel *adminKeyLabel_ = nullptr;
    QLabel *adminPeerSummaryLabel_ = nullptr;
    QLabel *adminWarningLabel_ = nullptr;
    QLabel *hubForwardingLabel_ = nullptr;
    QLabel *queuedFilesLabel_ = nullptr;

    QPlainTextEdit *adminPeerDetails_ = nullptr;
    QPlainTextEdit *routeDetails_ = nullptr;

    QWidget *routeGridHost_ = nullptr;
    QGridLayout *routeGrid_ = nullptr;
    QWidget *credentialsHost_ = nullptr;
    QVBoxLayout *credentialsLayout_ = nullptr;
    QWidget *adminDetailsHost_ = nullptr;
    QWidget *diagnosticsPanel_ = nullptr;

    QPushButton *refreshButton_ = nullptr;
    QPushButton *importButton_ = nullptr;
    QPushButton *clearQueueButton_ = nullptr;
    QPushButton *stageBatchButton_ = nullptr;
    QPushButton *connectAllButton_ = nullptr;
    QPushButton *addProfileButton_ = nullptr;
    QToolButton *adminDetailsToggle_ = nullptr;
    QToolButton *diagnosticsToggle_ = nullptr;
    QCheckBox *replaceExistingCheck_ = nullptr;

    QStringList queuedConfigPaths_;
    QJsonArray interfaces_;
    QJsonArray credentials_;
    QJsonObject wireguardState_;
    QJsonObject hubState_;
    QJsonObject wireguardResponse_;
    bool rebuildingCards_ = false;
};
