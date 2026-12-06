#pragma once

#include "core_api_client.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QMainWindow>

class QCheckBox;
class QComboBox;
class QLabel;
class QLineEdit;
class QPlainTextEdit;
class QPushButton;
class QTabWidget;
class QTableWidget;

class MainWindow final : public QMainWindow
{
    Q_OBJECT

public:
    explicit MainWindow(QWidget *parent = nullptr);

private:
    void buildUi();
    QWidget *buildOverviewPage();
    QWidget *buildBackendsPage();
    QWidget *buildStoragePage();
    QWidget *buildStorageLocationsPage();
    QWidget *buildModelStoragePage();
    QWidget *buildKnowledgeStoragePage();

    void loadSettings();
    void saveSettings();
    void checkCoreConnection();
    void refreshOverview();
    void refreshStorage();

    void refreshBackendTable();
    QString selectedBackendId() const;
    void openBackendDialog(bool editExisting);
    void removeSelectedBackend();
    void probeSelectedBackend();

    void saveStorageSettings();
    void saveModelStorageSettings();
    void prepareModelStorage();
    void refreshStorageDiagnostics();
    void refreshModelStorageDiagnostics();

    void handleApiResponse(const QString &endpoint, const QJsonObject &response);
    void handleApiFailure(const QString &endpoint, const QString &message);
    void showHealth(const QJsonObject &response);
    void showConnectionFailure(const QString &message);
    void populateStorageDiagnostics(const QJsonObject &response);
    void populateModelStores();
    void setStorageFields(const QJsonObject &storage);

    CoreApiClient apiClient_;

    QLineEdit *apiBaseUrlEdit_ = nullptr;
    QPushButton *checkConnectionButton_ = nullptr;
    QLabel *connectionStateLabel_ = nullptr;
    QLabel *serviceLabel_ = nullptr;
    QLabel *apiVersionLabel_ = nullptr;
    QLabel *checkedAtLabel_ = nullptr;
    QLabel *hardwareSummaryLabel_ = nullptr;
    QLabel *backendsSummaryLabel_ = nullptr;
    QLabel *runtimeSummaryLabel_ = nullptr;
    QLabel *jobsSummaryLabel_ = nullptr;

    QTabWidget *pages_ = nullptr;
    QTableWidget *backendsTable_ = nullptr;
    QPushButton *editBackendButton_ = nullptr;
    QPushButton *removeBackendButton_ = nullptr;
    QPushButton *probeBackendButton_ = nullptr;
    QJsonArray backends_;
    QJsonArray providers_;

    QLineEdit *fastWorkspacePathEdit_ = nullptr;
    QLineEdit *renderStagingPathEdit_ = nullptr;
    QLineEdit *projectsPathEdit_ = nullptr;
    QLineEdit *documentIntakePathEdit_ = nullptr;
    QLineEdit *assetArchivePathEdit_ = nullptr;
    QCheckBox *assetArchiveEnabledCheck_ = nullptr;
    QCheckBox *stageArchiveOnDemandCheck_ = nullptr;
    QComboBox *stagingCleanupPolicyCombo_ = nullptr;
    QLabel *knowledgeLegacyPathLabel_ = nullptr;
    QTableWidget *storageDiagnosticsTable_ = nullptr;
    QJsonObject storageSettings_;

    QLineEdit *modelStorageRootEdit_ = nullptr;
    QTableWidget *modelStoresTable_ = nullptr;
    QPlainTextEdit *modelStorageDiagnosticsView_ = nullptr;
    QPlainTextEdit *modelStoreDiscoveryView_ = nullptr;
    QLabel *modelStoragePolicyLabel_ = nullptr;
    QJsonObject modelStorageSettings_;
    QJsonObject suggestedProviderPaths_;
};