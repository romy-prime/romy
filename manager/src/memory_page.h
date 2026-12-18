#pragma once

#include <QJsonArray>
#include <QJsonObject>
#include <QStringList>
#include <QWidget>

class CoreApiClient;
class QCheckBox;
class QComboBox;
class QDoubleSpinBox;
class QGroupBox;
class QLabel;
class QLineEdit;
class QPlainTextEdit;
class QPushButton;
class QSpinBox;
class QTabWidget;
class QTableWidget;
class QTimer;

class MemoryPage final : public QWidget
{
    Q_OBJECT

public:
    explicit MemoryPage(CoreApiClient *api, QWidget *parent = nullptr);

    void refresh();
    void setExpertMode(bool enabled);

private:
    void buildUi();
    QWidget *buildKnowledgeBuilderTab(QWidget *parent);
    QWidget *buildVisualGalleryTab(QWidget *parent);
    QWidget *buildWebAbsorptionTab(QWidget *parent);
    QWidget *buildIntakeTab(QWidget *parent);
    QWidget *buildMemoryTiersTab(QWidget *parent);

    void handleResponse(const QString &endpoint, const QJsonObject &response);
    void handleFailure(const QString &endpoint, const QString &message);

    void populateStatus(const QJsonObject &memoryObj);
    void populateCollections();
    void populateRecords();
    void populateKnowledge();
    void populateQueue();
    void refreshSelectedCollectionDocs();
    void populateAssets();
    void populateWebJobs();
    void populateVisionJobs();
    void refreshWebJobs();
    void refreshVisionJobs();
    void previewWebAbsorption();
    void startWebAbsorption();
    void cancelSelectedWebAbsorption();
    void showSelectedWebAbsorptionDetails();
    void addIntakeFiles();
    void removeSelectedIntakeFiles();
    void processIntakeFiles();
    void queueIntakeFiles(const QStringList &paths);

    // Knowledge Base Builder actions
    void openCreateOrEditCollectionDialog(bool editing);
    void toggleSelectedCollectionEnabled();
    void deleteSelectedCollection();
    void openAddKnowledgeDialog();
    void importFilesToKnowledge();
    void importFolderToKnowledge();
    void addVisualReferenceToKnowledge();
    void openEditSelectedDocument();
    void showDocumentEditorDialog(const QJsonObject &doc);
    void deleteSelectedDocument();
    void runTopicRecallPreview();

    // Memory & Tiers actions
    void triggerConsolidation();
    void triggerLifecycle();
    void togglePinSelectedRecord();
    void promoteSelectedRecord();
    void demoteSelectedRecord();
    void reviewSelectedQueue(const QString &decision);

    QJsonObject selectedCollectionObj() const;
    QString selectedCollectionSlug() const;
    QString selectedDocId() const;
    QString selectedRecordId() const;
    bool selectedRecordPinned() const;
    QString selectedQueueJobId() const;

    CoreApiClient *api_ = nullptr;
    bool expertMode_ = false;
    QString activeCollectionSlug_;
    QString pendingEditDocId_;

    QTabWidget *tabs_ = nullptr;
    QLabel *everydaySummaryLabel_ = nullptr;
    QLabel *ramCardLabel_ = nullptr;
    QLabel *warmCardLabel_ = nullptr;
    QLabel *kbCardLabel_ = nullptr;
    QLabel *deepCardLabel_ = nullptr;
    QLabel *statusBannerLabel_ = nullptr;
    QPushButton *refreshBtn_ = nullptr;

    // Tab 1: Knowledge Base Builder
    QTableWidget *collectionsTable_ = nullptr;
    QPushButton *newCollectionBtn_ = nullptr;
    QPushButton *editCollectionBtn_ = nullptr;
    QPushButton *toggleCollectionBtn_ = nullptr;
    QPushButton *deleteCollectionBtn_ = nullptr;

    QLabel *topicHeaderLabel_ = nullptr;
    QLabel *topicMetaLabel_ = nullptr;
    QPushButton *addKnowledgeBtn_ = nullptr;
    QPushButton *importFilesBtn_ = nullptr;
    QPushButton *importFolderBtn_ = nullptr;
    QPushButton *addVisualRefBtn_ = nullptr;
    QTableWidget *kbTable_ = nullptr;
    QPushButton *editDocBtn_ = nullptr;
    QPushButton *deleteDocBtn_ = nullptr;
    QLineEdit *topicSearchEdit_ = nullptr;
    QPushButton *topicSearchBtn_ = nullptr;
    QPlainTextEdit *topicRecallPreview_ = nullptr;

    // Tab 2: Visual & Media Gallery
    QComboBox *galleryCategoryCombo_ = nullptr;
    QLineEdit *gallerySearchEdit_ = nullptr;
    QTableWidget *assetsTable_ = nullptr;

    // Tab 3: Polite Web Absorption
    QLineEdit *webSeedEdit_ = nullptr;
    QComboBox *webCollectionCombo_ = nullptr;
    QComboBox *webScopeCombo_ = nullptr;
    QSpinBox *webMaxPagesSpin_ = nullptr;
    QDoubleSpinBox *webMinDelaySpin_ = nullptr;
    QDoubleSpinBox *webMaxDelaySpin_ = nullptr;
    QComboBox *webRouteCombo_ = nullptr;
    QLabel *webRouteSummaryLabel_ = nullptr;
    QLabel *webFeedbackLabel_ = nullptr;
    QPlainTextEdit *webPreviewEdit_ = nullptr;
    QTableWidget *webJobsTable_ = nullptr;
    QPlainTextEdit *webJobDetailsEdit_ = nullptr;
    QPushButton *webCancelBtn_ = nullptr;
    QTimer *webPollTimer_ = nullptr;

    // Tab 4: Vivid Drop Files, Archives, Notes & Vision
    QLabel *intakeCapabilitiesLabel_ = nullptr;
    QTableWidget *intakeQueueTable_ = nullptr;
    QComboBox *intakeCollectionCombo_ = nullptr;
    QComboBox *intakeStoragePolicyCombo_ = nullptr;
    QCheckBox *intakeVisionCheck_ = nullptr;
    QPushButton *intakeProcessBtn_ = nullptr;
    QPlainTextEdit *intakeResultsEdit_ = nullptr;
    QTableWidget *visionJobsTable_ = nullptr;
    QTimer *visionPollTimer_ = nullptr;
    QStringList intakePaths_;

    // Tab 5: Memory & Tiers
    QPushButton *consolidateBtn_ = nullptr;
    QPushButton *lifecycleBtn_ = nullptr;
    QLineEdit *searchEdit_ = nullptr;
    QComboBox *tierFilterCombo_ = nullptr;
    QTableWidget *recordsTable_ = nullptr;
    QPushButton *pinRecordBtn_ = nullptr;
    QPushButton *promoteRecordBtn_ = nullptr;
    QPushButton *demoteRecordBtn_ = nullptr;

    // Expert-only deep diagnostics & curation review queue.
    QGroupBox *layersExpertBox_ = nullptr;
    QTableWidget *layersTable_ = nullptr;
    QGroupBox *queueExpertBox_ = nullptr;
    QTableWidget *queueTable_ = nullptr;
    QPushButton *approveQueueBtn_ = nullptr;
    QPushButton *dismissQueueBtn_ = nullptr;

    QJsonArray collections_;
    QJsonArray records_;
    QJsonArray kbDocs_;
    QJsonArray assets_;
    QJsonArray webJobs_;
    QJsonArray visionJobs_;
    QJsonArray queue_;
};
