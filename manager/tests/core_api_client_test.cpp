#include "../src/core_api_client.h"

#include <QtTest>

class CoreApiClientTest final : public QObject
{
    Q_OBJECT

private slots:
    void appendsHealthToVersionedApiBase();
    void normalizesTrailingAndLeadingSlashes();
    void removesQueryAndFragmentFromBaseUrl();
};

void CoreApiClientTest::appendsHealthToVersionedApiBase()
{
    const QUrl baseUrl(QStringLiteral("http://127.0.0.1:8092/api/v1"));
    const QUrl healthUrl = CoreApiClient::endpointUrl(
        baseUrl, QStringLiteral("health"));

    QCOMPARE(healthUrl.scheme(), QStringLiteral("http"));
    QCOMPARE(healthUrl.host(), QStringLiteral("127.0.0.1"));
    QCOMPARE(healthUrl.port(), 8092);
    QCOMPARE(healthUrl.path(), QStringLiteral("/api/v1/health"));
}

void CoreApiClientTest::normalizesTrailingAndLeadingSlashes()
{
    const QUrl baseUrl(QStringLiteral("http://127.0.0.1:8092/api/v1/"));
    const QUrl healthUrl = CoreApiClient::endpointUrl(
        baseUrl, QStringLiteral("/health"));

    QCOMPARE(healthUrl.path(), QStringLiteral("/api/v1/health"));
}

void CoreApiClientTest::removesQueryAndFragmentFromBaseUrl()
{
    const QUrl baseUrl(QStringLiteral("http://127.0.0.1:8092/api/v1?ignored=yes#fragment"));
    const QUrl endpoint = CoreApiClient::endpointUrl(
        baseUrl, QStringLiteral("settings/storage"));

    QCOMPARE(endpoint.path(), QStringLiteral("/api/v1/settings/storage"));
    QVERIFY(endpoint.query().isEmpty());
    QVERIFY(endpoint.fragment().isEmpty());
}

QTEST_GUILESS_MAIN(CoreApiClientTest)

#include "core_api_client_test.moc"
