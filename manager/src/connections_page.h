#pragma once

#include "core_api_client.h"

#include <QWidget>

class QLabel;
class QPlainTextEdit;
class QPushButton;
class QTableWidget;

class ConnectionsPage final : public QWidget
{
public:
    explicit ConnectionsPage(CoreApiClient *api, QWidget *parent = nullptr);

    void refresh();

private:
    void showWireGuard(const QJsonObject &response);
    void showHub(const QJsonObject &response);
    void showFailure(const QString &endpoint, const QString &message);
    void importWireGuardConfigs();
    void connectOutboundPool();

    CoreApiClient *api_ = nullptr;
    QLabel *statusLabel_ = nullptr;
    QLabel *adminSummaryLabel_ = nullptr;
    QLabel *adminKeyLabel_ = nullptr;
    QLabel *adminPeerSummaryLabel_ = nullptr;
    QLabel *hubForwardingLabel_ = nullptr;
    QLabel *routerSummaryLabel_ = nullptr;
    QPlainTextEdit *adminPeerDetails_ = nullptr;
    QPlainTextEdit *routeDetails_ = nullptr;
    QTableWidget *interfacesTable_ = nullptr;
    QPushButton *refreshButton_ = nullptr;
    QPushButton *importButton_ = nullptr;
    QPushButton *connectAllButton_ = nullptr;
};
