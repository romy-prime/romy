#pragma once

#include "core_api_client.h"

#include <QWidget>

class QComboBox;
class QGridLayout;
class QGroupBox;
class QLabel;
class QLineEdit;
class QPlainTextEdit;
class QPushButton;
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
    void saveCredential();
    void showFailure(const QString &endpoint, const QString &message);
    void importWireGuardConfigs();
    void connectOutboundPool();
    void toggleCredentialForm();

    CoreApiClient *api_ = nullptr;

    QLabel *statusLabel_ = nullptr;
    QLabel *adminSummaryLabel_ = nullptr;
    QLabel *adminKeyLabel_ = nullptr;
    QLabel *adminPeerSummaryLabel_ = nullptr;
    QLabel *adminAccessWarning_ = nullptr;
    QLabel *hubForwardingLabel_ = nullptr;
    QLabel *routerSummaryLabel_ = nullptr;

    QPlainTextEdit *adminPeerDetails_ = nullptr;
    QPlainTextEdit *routeDetails_ = nullptr;

    QWidget *interfacesHost_ = nullptr;
    QGridLayout *interfacesLayout_ = nullptr;
    QWidget *credentialsHost_ = nullptr;
    QGridLayout *credentialsLayout_ = nullptr;
    QWidget *diagnosticsBody_ = nullptr;
    QGroupBox *credentialFormBox_ = nullptr;

    QComboBox *credentialKind_ = nullptr;
    QComboBox *credentialProvider_ = nullptr;
    QLineEdit *credentialName_ = nullptr;
    QLineEdit *credentialEndpoint_ = nullptr;
    QLineEdit *credentialDNS_ = nullptr;
    QLineEdit *credentialUsername_ = nullptr;
    QLineEdit *credentialSecret_ = nullptr;

    QPushButton *saveCredentialButton_ = nullptr;
    QPushButton *refreshButton_ = nullptr;
    QPushButton *importButton_ = nullptr;
    QPushButton *connectAllButton_ = nullptr;
    QPushButton *addProfileButton_ = nullptr;
    QPushButton *diagnosticsToggle_ = nullptr;
};
