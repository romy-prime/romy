#pragma once

#include "core_api_client.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QList>
#include <QSet>
#include <QString>
#include <QStringList>
#include <QWidget>

class QCheckBox;
class QComboBox;
class QEvent;
class QLabel;
class QLineEdit;
class QPushButton;
class QTabWidget;
class QTableWidget;
class QTableWidgetItem;
class QTimer;

struct InstalledModelRow
{
    QString key;
    QString modelId;
    QString displayName;
    QString provider;
    QString storePath;
    QString storeLabel;
    QString digest;
    QString format;
    QString family;
    QString parameterSize;
    QString quantization;
    double sizeBytes = 0.0;
    QString primaryDeleteBackendId;
    bool canDelete = false;
    QStringList consumerBackendIds;
    QStringList consumerPipeLabels;
};

struct InstalledInventoryError
{
    QString backendId;
    QString backendName;
    QString error;
};

struct AggregatedInstalledInventory
{
    QList<InstalledModelRow> rows;
    QList<InstalledInventoryError> errors;
    double totalBytes = 0.0;
};

AggregatedInstalledInventory aggregateInstalledModels(
    const QJsonArray &installedModelBackends,
    const QJsonArray &backendsMeta,
    const QJsonArray &providersMeta,
    bool groupSharedStores = true);

bool matchesInstalledModelFilter(
    const InstalledModelRow &row,
    const QString &needleLower,
    const QString &pipeFilterId);

class ModelsJobsPage final : public QWidget
{
    Q_OBJECT

public:
    explicit ModelsJobsPage(CoreApiClient *api, QWidget *parent = nullptr);

    void refresh();
    void refreshInstalled();
    void refreshJobs();
    void setPollingActive(bool active);
    void showInstalledTab();
    void setModelStorageRoot(const QString &rootPath);
    void setRuntimeProviders(const QJsonArray &runtimeProviders);

signals:
    void statusMessage(const QString &message, int timeoutMs = 6000);
    void openCatalogRequested();

protected:
    bool eventFilter(QObject *watched, QEvent *event) override;

private:
    struct PendingDeleteItem
    {
        QString key;
        QString backendId;
        QString modelId;
        double sizeBytes = 0.0;
    };

    void handleResponse(const QString &endpoint, const QJsonObject &response);
    void handleFailure(const QString &endpoint, const QString &message);

    void populatePipeFilter();
    void rebuildInstalledTable();
    void populateJobsTable();
    void updateSelectionSummary();
    void handleInstalledItemChanged(QTableWidgetItem *item);

    QList<PendingDeleteItem> collectTargetsForRemoval() const;
    void startBulkRemoval();
    void dispatchNextDelete();
    void finishBulkRemoval();

    void openPullModelDialog();
    void cancelSelectedJob();
    QString selectedJobId() const;
    bool isBackendManaged(const QString &backendId) const;
    bool isProviderLifecycleAvailable(const QString &providerId) const;

    CoreApiClient *api_ = nullptr;
    QTabWidget *tabs_ = nullptr;

    // Installed Models tab
    QLineEdit *filterEdit_ = nullptr;
    QComboBox *pipeFilterCombo_ = nullptr;
    QCheckBox *groupSharedStoresCheck_ = nullptr;
    QPushButton *pullModelButton_ = nullptr;
    QPushButton *refreshInstalledButton_ = nullptr;
    QLabel *inventoryErrorBanner_ = nullptr;
    QTableWidget *installedTable_ = nullptr;
    QLabel *installedSummaryLabel_ = nullptr;
    QPushButton *checkVisibleButton_ = nullptr;
    QPushButton *clearChecksButton_ = nullptr;
    QPushButton *removeSelectedButton_ = nullptr;

    // Download Jobs tab
    QTableWidget *jobsTable_ = nullptr;
    QLabel *jobsSummaryLabel_ = nullptr;
    QPushButton *cancelJobButton_ = nullptr;
    QTimer *jobsPollTimer_ = nullptr;

    // State
    QJsonArray installedModelBackends_;
    QJsonArray backends_;
    QJsonArray providers_;
    QJsonArray runtimeProviders_;
    QJsonArray modelJobs_;
    QString modelStorageRoot_;

    QList<InstalledModelRow> aggregatedRows_;
    QList<InstalledModelRow> visibleRows_;
    QSet<QString> checkedKeys_;
    bool updatingTable_ = false;
    bool expectingPullDialogInstall_ = false;
    QString pendingCancelJobId_;

    // Sequential bulk removal queue
    bool bulkDeleting_ = false;
    QList<PendingDeleteItem> deleteQueue_;
    PendingDeleteItem activeDelete_;
    int deleteTotalCount_ = 0;
    int deleteCompletedCount_ = 0;
    double deleteReclaimedBytes_ = 0.0;
    QStringList deleteSucceeded_;
    QStringList deleteFailures_;
};
