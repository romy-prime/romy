#include "../src/models_jobs_page.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QtTest>

class ModelsInventoryTest final : public QObject
{
    Q_OBJECT

private slots:
    void deduplicatesSharedStoreModelsAcrossPipes();
    void rawModeExpandsPerBackendRows();
    void separatesDistinctStoresAndTracksInventoryErrors();
    void filtersByMultiTokenQueryAndPipe();
};

namespace {

QJsonObject makeBackendEntry(const QString &id, const QString &name, const QString &provider,
                             const QString &storePath, const QString &execTarget,
                             const QJsonArray &models, const QString &error = {})
{
    QJsonObject b{
        {QStringLiteral("id"), id},
        {QStringLiteral("name"), name},
        {QStringLiteral("provider"), provider},
        {QStringLiteral("storage_path"), storePath},
        {QStringLiteral("execution_target"), execTarget},
        {QStringLiteral("enabled"), true},
    };
    QJsonObject entry{{QStringLiteral("backend"), b}};
    if (!error.isEmpty()) {
        entry.insert(QStringLiteral("error"), error);
    } else {
        entry.insert(QStringLiteral("models"), models);
    }
    return entry;
}

QJsonObject makeModel(const QString &id, double sizeBytes, const QString &digest,
                      const QString &family, const QString &params, const QString &quant)
{
    return QJsonObject{
        {QStringLiteral("name"), id},
        {QStringLiteral("model"), id},
        {QStringLiteral("size"), sizeBytes},
        {QStringLiteral("digest"), digest},
        {QStringLiteral("details"), QJsonObject{
            {QStringLiteral("format"), QStringLiteral("gguf")},
            {QStringLiteral("family"), family},
            {QStringLiteral("parameter_size"), params},
            {QStringLiteral("quantization_level"), quant},
        }},
    };
}

} // namespace

void ModelsInventoryTest::deduplicatesSharedStoreModelsAcrossPipes()
{
    const double devstralBytes = 14.3 * 1024.0 * 1024.0 * 1024.0;
    const double gemmaBytes = 5.2 * 1024.0 * 1024.0 * 1024.0;
    const QJsonArray sharedModels{
        makeModel(QStringLiteral("devstral:latest"), devstralBytes, QStringLiteral("sha256:aaa"),
                  QStringLiteral("llama"), QStringLiteral("24B"), QStringLiteral("Q4_K_M")),
        makeModel(QStringLiteral("gemma4:latest"), gemmaBytes, QStringLiteral("sha256:bbb"),
                  QStringLiteral("gemma4"), QStringLiteral("8B"), QStringLiteral("Q4_K_M")),
    };

    const QString store = QStringLiteral("/home/ai_ssd/models/providers/ollama/models");
    const QJsonArray installed{
        makeBackendEntry(QStringLiteral("ollama-local"), QStringLiteral("Ollama CUDA"),
                         QStringLiteral("ollama"), store, QStringLiteral("cuda"), sharedModels),
        makeBackendEntry(QStringLiteral("ollama-legacy-11435"), QStringLiteral("Ollama iGPU"),
                         QStringLiteral("ollama"), store + QStringLiteral("/"), QStringLiteral("vulkan"), sharedModels),
        makeBackendEntry(QStringLiteral("ollama-legacy-11436"), QStringLiteral("Ollama CPU"),
                         QStringLiteral("ollama"), store, QStringLiteral("cpu"), sharedModels),
    };
    const QJsonArray meta{
        QJsonObject{{QStringLiteral("id"), QStringLiteral("ollama-local")}, {QStringLiteral("compute_tag"), QStringLiteral("CUDA")}},
        QJsonObject{{QStringLiteral("id"), QStringLiteral("ollama-legacy-11435")}, {QStringLiteral("compute_tag"), QStringLiteral("Vulkan")}},
        QJsonObject{{QStringLiteral("id"), QStringLiteral("ollama-legacy-11436")}, {QStringLiteral("compute_tag"), QStringLiteral("CPU")}},
    };
    const QJsonArray providers{
        QJsonObject{{QStringLiteral("id"), QStringLiteral("ollama")}, {QStringLiteral("status"), QStringLiteral("available")}},
    };

    const AggregatedInstalledInventory inv = aggregateInstalledModels(installed, meta, providers, true);
    QCOMPARE(inv.rows.size(), 2);
    QCOMPARE(inv.errors.size(), 0);
    QVERIFY(qAbs(inv.totalBytes - (devstralBytes + gemmaBytes)) < 1.0);

    const InstalledModelRow &dev = inv.rows.at(0);
    QCOMPARE(dev.modelId, QStringLiteral("devstral:latest"));
    QCOMPARE(dev.consumerBackendIds.size(), 3);
    QVERIFY(dev.canDelete);
    QCOMPARE(dev.primaryDeleteBackendId, QStringLiteral("ollama-local"));
    QVERIFY(dev.storeLabel.contains(QStringLiteral("shared")));
    QVERIFY(dev.consumerPipeLabels.join(QStringLiteral(", ")).contains(QStringLiteral("CUDA")));
    QVERIFY(dev.consumerPipeLabels.join(QStringLiteral(", ")).contains(QStringLiteral("CPU")));
}

void ModelsInventoryTest::rawModeExpandsPerBackendRows()
{
    const QJsonArray models{
        makeModel(QStringLiteral("devstral:latest"), 1000.0, QStringLiteral("sha256:aaa"),
                  QStringLiteral("llama"), QStringLiteral("24B"), QStringLiteral("Q4_K_M")),
    };
    const QString store = QStringLiteral("/home/ai_ssd/models/providers/ollama/models");
    const QJsonArray installed{
        makeBackendEntry(QStringLiteral("ollama-local"), QStringLiteral("CUDA"),
                         QStringLiteral("ollama"), store, QStringLiteral("cuda"), models),
        makeBackendEntry(QStringLiteral("ollama-legacy-11436"), QStringLiteral("CPU"),
                         QStringLiteral("ollama"), store, QStringLiteral("cpu"), models),
    };
    const QJsonArray providers{
        QJsonObject{{QStringLiteral("id"), QStringLiteral("ollama")}, {QStringLiteral("status"), QStringLiteral("available")}},
    };

    const AggregatedInstalledInventory inv = aggregateInstalledModels(installed, {}, providers, false);
    QCOMPARE(inv.rows.size(), 2);
    QCOMPARE(inv.rows.at(0).consumerBackendIds.size(), 1);
    QCOMPARE(inv.rows.at(1).consumerBackendIds.size(), 1);
}

void ModelsInventoryTest::separatesDistinctStoresAndTracksInventoryErrors()
{
    const QJsonArray m1{
        makeModel(QStringLiteral("qwen2.5:14b"), 8000.0, QStringLiteral("sha256:111"),
                  QStringLiteral("qwen2"), QStringLiteral("14B"), QStringLiteral("Q4_K_M")),
    };
    const QJsonArray installed{
        makeBackendEntry(QStringLiteral("ollama-a"), QStringLiteral("Store A"),
                         QStringLiteral("ollama"), QStringLiteral("/store/a"), QStringLiteral("cuda"), m1),
        makeBackendEntry(QStringLiteral("llama-cpu"), QStringLiteral("llama.cpp CPU"),
                         QStringLiteral("llama.cpp"), QStringLiteral("/store/gguf"), QStringLiteral("cpu"), m1),
        makeBackendEntry(QStringLiteral("broken-backend"), QStringLiteral("Broken"),
                         QStringLiteral("ollama"), QStringLiteral("/store/b"), QStringLiteral("cpu"), {},
                         QStringLiteral("connection refused")),
    };
    const QJsonArray providers{
        QJsonObject{{QStringLiteral("id"), QStringLiteral("ollama")}, {QStringLiteral("status"), QStringLiteral("available")}},
    };

    const AggregatedInstalledInventory inv = aggregateInstalledModels(installed, {}, providers, true);
    QCOMPARE(inv.rows.size(), 2);
    QCOMPARE(inv.errors.size(), 1);
    QCOMPARE(inv.errors.first().backendId, QStringLiteral("broken-backend"));

    bool foundOllamaDeletable = false;
    bool foundLlamaReadOnly = false;
    for (const InstalledModelRow &r : inv.rows) {
        if (r.provider == QStringLiteral("ollama")) {
            foundOllamaDeletable = r.canDelete;
        } else if (r.provider == QStringLiteral("llama.cpp")) {
            foundLlamaReadOnly = !r.canDelete;
        }
    }
    QVERIFY(foundOllamaDeletable);
    QVERIFY(foundLlamaReadOnly);
}

void ModelsInventoryTest::filtersByMultiTokenQueryAndPipe()
{
    InstalledModelRow row;
    row.modelId = QStringLiteral("qwen2.5-coder:32b");
    row.family = QStringLiteral("qwen2");
    row.parameterSize = QStringLiteral("32B");
    row.quantization = QStringLiteral("Q4_K_M");
    row.provider = QStringLiteral("ollama");
    row.storeLabel = QStringLiteral("ollama · shared (3 pipes)");
    row.consumerBackendIds = {QStringLiteral("ollama-local"), QStringLiteral("ollama-legacy-11436")};
    row.consumerPipeLabels = {QStringLiteral("CUDA (ollama-local)"), QStringLiteral("CPU (ollama-legacy-11436)")};

    QVERIFY(matchesInstalledModelFilter(row, QString(), QString()));
    QVERIFY(matchesInstalledModelFilter(row, QStringLiteral("qwen 32b"), QString()));
    QVERIFY(matchesInstalledModelFilter(row, QStringLiteral("q4_k_m cpu"), QString()));
    QVERIFY(!matchesInstalledModelFilter(row, QStringLiteral("qwen 7b"), QString()));
    QVERIFY(matchesInstalledModelFilter(row, QStringLiteral("coder"), QStringLiteral("ollama-legacy-11436")));
    QVERIFY(!matchesInstalledModelFilter(row, QStringLiteral("coder"), QStringLiteral("ollama-other")));
}

QTEST_GUILESS_MAIN(ModelsInventoryTest)

#include "models_inventory_test.moc"
