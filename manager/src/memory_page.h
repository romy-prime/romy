#pragma once

#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>

class CoreApiClient;
class QComboBox;
class QGroupBox;
class QLabel;
class QLineEdit;
class QPushButton;
class QTableWidget;

class MemoryPage final : public QWidget
{
    Q_OBJECT

public:
    explicit MemoryPage(CoreApiClient *api, QWidget *parent = nullptr);

    void refresh();
    void setExpertMode(bool enabled);

private:
    void buildUi();
    void handleResponse(const QString &endpoint, const QJsonObject &response);
    void handleFailure(const QString &endpoint, const QString &message);

    void populateStatus(const QJsonObject &memoryObj);
    void populateRecords();
    void populateKnowledge();
    void populateQueue();

    void openAddKnowledgeDialog();
    void importFileToKnowledge();
    void triggerConsolidation();
    void triggerLifecycle();
    void togglePinSelectedRecord();
    void promoteSelectedRecord();
    void demoteSelectedRecord();
    void reviewSelectedQueue(const QString &decision);

    QString selectedRecordId() const;
    bool selectedRecordPinned() const;
    QString selectedQueueJobId() const;

    CoreApiClient *api_ = nullptr;
    bool expertMode_ = false;

    QLabel *everydaySummaryLabel_ = nullptr;
    QLabel *ramCardLabel_ = nullptr;
    QLabel *warmCardLabel_ = nullptr;
    QLabel *kbCardLabel_ = nullptr;
    QLabel *deepCardLabel_ = nullptr;
    QLabel *statusBannerLabel_ = nullptr;

    QPushButton *addKnowledgeBtn_ = nullptr;
    QPushButton *importFileBtn_ = nullptr;
    QPushButton *consolidateBtn_ = nullptr;
    QPushButton *lifecycleBtn_ = nullptr;
    QPushButton *refreshBtn_ = nullptr;

    QLineEdit *searchEdit_ = nullptr;
    QComboBox *tierFilterCombo_ = nullptr;
    QTableWidget *recordsTable_ = nullptr;
    QPushButton *pinRecordBtn_ = nullptr;
    QPushButton *promoteRecordBtn_ = nullptr;
    QPushButton *demoteRecordBtn_ = nullptr;

    QTableWidget *kbTable_ = nullptr;

    // Expert-only deep diagnostics & curation review queue.
    QGroupBox *layersExpertBox_ = nullptr;
    QTableWidget *layersTable_ = nullptr;
    QGroupBox *queueExpertBox_ = nullptr;
    QTableWidget *queueTable_ = nullptr;
    QPushButton *approveQueueBtn_ = nullptr;
    QPushButton *dismissQueueBtn_ = nullptr;

    QJsonArray records_;
    QJsonArray kbDocs_;
    QJsonArray queue_;
};
