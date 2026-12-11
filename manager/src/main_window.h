#pragma once

#include "core_api_client.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QMainWindow>

class QCheckBox;
class QComboBox;
class QLabel;
class QLineEdit;
class QListWidget;
class QPlainTextEdit;
class QPushButton;
class QStackedWidget;
class QTabWidget;
class QTableWidget;
class QTimer;
class AssignmentsPage;
class CatalogPage;
class HomePage;
class ImportsPage;
class MemoryPage;
class PipelinesPage;
class RuntimePage;

class MainWindow final : public QMainWindow
{
    Q_OBJECT

public:
    explicit MainWindow(QWidget *parent = nullptr);

private:
    void applyTheme();
    void buildUi();
    void openRomyFace();
    void openEnvironmentInstaller();
    void setExpertMode(bool enabled);
    void navigateTo(int sectionIndex);
    QWidget *buildAdvancedPage();
    QWidget *buildOverviewPage();
    QWidget *buildBackendsPage();
    QWidget *buildModelsPage();
    QWidget *buildStoragePage();
    QWidget *buildStorageLocationsPage();
    QWidget *buildModelStoragePage();
    QWidget *buildKnowledgeStoragePage();

    void loadSettings();
    void saveSettings();
    void checkCoreConnection();
    void refreshOverview();
    void refreshStorage();
    void refreshModels();
    void refreshInstalledModels();
    void refreshUnifiedModelCatalogue();
    void refreshModelJobs();
    void searchLibraryModels();
    void populateModelTargetBackends();
    void populateInstalledModels();
    void populateUnifiedModelCatalogue();
    void populateLibraryResults();
    void populateModelJobs();
    void installSelectedModel();
    void deleteSelectedModel();
    void cancelSelectedModelJob();
    QString selectedModelJobId() const;

    void refreshBackendTable();
    void refreshDiscoveredTable();
    QString selectedBackendId() const;
    bool isBackendManaged(const QString &backendId) const;
    bool isBackendEnabled(const QString &backendId) const;
    QJsonObject connectorSummaryFor(const QString &backendId) const;
    void openBackendDialog(bool editExisting);
    void removeSelectedBackend();
    void probeSelectedBackend();
    void checkSelectedConnectorHealth();
    void scanLocalServices();
    void declineSelectedDiscovered();
    void restoreSelectedDiscovered();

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
    bool installerPromptedOnStartup_ = false;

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

    QListWidget *navList_ = nullptr;
    QCheckBox *expertModeCheck_ = nullptr;
    QPushButton *toggleConnBtn_ = nullptr;
    QStackedWidget *mainStack_ = nullptr;
    QWidget *connectionDrawer_ = nullptr;
    QTabWidget *pages_ = nullptr;
    HomePage *homePage_ = nullptr;
    PipelinesPage *pipelinesPage_ = nullptr;
    CatalogPage *catalogPage_ = nullptr;
    MemoryPage *memoryPage_ = nullptr;
    AssignmentsPage *assignmentsPage_ = nullptr;
    ImportsPage *importsPage_ = nullptr;
    RuntimePage *runtimePage_ = nullptr;
    QTableWidget *backendsTable_ = nullptr;
    QPushButton *editBackendButton_ = nullptr;
    QPushButton *checkHealthButton_ = nullptr;
    QPushButton *removeBackendButton_ = nullptr;
    QPushButton *probeBackendButton_ = nullptr;
    QTableWidget *discoveredTable_ = nullptr;
    QPushButton *scanLocalButton_ = nullptr;
    QPushButton *declineDiscoveredButton_ = nullptr;
    QPushButton *restoreDiscoveredButton_ = nullptr;
    QJsonArray backends_;
    QJsonArray connectors_;
    QJsonArray discoveredServices_;
    QJsonArray providers_;
    QJsonArray connectorTypes_;
    QJsonArray runtimeProviders_;

    QTableWidget *installedModelsTable_ = nullptr;
    QTableWidget *unifiedCatalogueTable_ = nullptr;
    QTableWidget *libraryResultsTable_ = nullptr;
    QTableWidget *modelJobsTable_ = nullptr;
    QComboBox *modelTargetBackendCombo_ = nullptr;
    QLineEdit *librarySearchEdit_ = nullptr;
    QLineEdit *modelNameEdit_ = nullptr;
    QPushButton *installModelButton_ = nullptr;
    QPushButton *deleteSelectedModelButton_ = nullptr;
    QPushButton *cancelModelJobButton_ = nullptr;
    QJsonArray installedModelBackends_;
    QJsonArray libraryResults_;
    QJsonArray modelJobs_;
    QJsonObject unifiedModelCatalogue_;
    QTimer *modelJobsTimer_ = nullptr;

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