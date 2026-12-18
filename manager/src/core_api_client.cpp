#include "core_api_client.h"

#include <QJsonDocument>
#include <QJsonParseError>
#include <QFile>
#include <QFileInfo>
#include <QHttpMultiPart>
#include <QHttpPart>
#include <QNetworkReply>
#include <QNetworkRequest>
#include <QTimer>

CoreApiClient::CoreApiClient(QObject *parent)
    : QObject(parent),
      baseUrl_(QStringLiteral("http://127.0.0.1:8092/api/v1"))
{
}

void CoreApiClient::setBaseUrl(const QUrl &url)
{
    baseUrl_ = url;
}

QUrl CoreApiClient::baseUrl() const
{
    return baseUrl_;
}

QUrl CoreApiClient::endpointUrl(const QUrl &baseUrl, const QString &endpoint)
{
    return endpointUrl(baseUrl, endpoint, QUrlQuery{});
}

QUrl CoreApiClient::endpointUrl(const QUrl &baseUrl, const QString &endpoint,
                                const QUrlQuery &query)
{
    QUrl result = baseUrl;

    QString basePath = result.path();
    while (basePath.endsWith(QLatin1Char('/'))) {
        basePath.chop(1);
    }

    QString endpointPath = endpoint;
    while (endpointPath.startsWith(QLatin1Char('/'))) {
        endpointPath.remove(0, 1);
    }

    if (!basePath.endsWith(QLatin1Char('/'))) {
        basePath.append(QLatin1Char('/'));
    }

    result.setPath(basePath + endpointPath);
    result.setQuery(query);
    result.setFragment(QString());
    return result;
}

void CoreApiClient::getJson(const QString &endpoint)
{
    sendJsonRequest(QByteArrayLiteral("GET"), endpoint);
}

void CoreApiClient::getJson(const QString &endpoint, const QUrlQuery &query)
{
    sendJsonRequest(QByteArrayLiteral("GET"), endpoint, {}, query);
}

void CoreApiClient::postJson(const QString &endpoint, const QJsonObject &body)
{
    sendJsonRequest(QByteArrayLiteral("POST"), endpoint, body);
}

void CoreApiClient::putJson(const QString &endpoint, const QJsonObject &body)
{
    sendJsonRequest(QByteArrayLiteral("PUT"), endpoint, body);
}

void CoreApiClient::patchJson(const QString &endpoint, const QJsonObject &body)
{
    sendJsonRequest(QByteArrayLiteral("PATCH"), endpoint, body);
}

void CoreApiClient::deleteJson(const QString &endpoint)
{
    sendJsonRequest(QByteArrayLiteral("DELETE"), endpoint);
}

void CoreApiClient::uploadKnowledgeFiles(const QStringList &paths,
                                            const QString &collection,
                                            const QString &storagePolicy,
                                            bool visionPass)
{
    const QString endpoint = QStringLiteral("knowledge/intake/upload");
    if (paths.isEmpty() || paths.size() > 20) {
        emit requestFailed(endpoint, tr("Select between 1 and 20 files for ingestion."));
        return;
    }
    const QString scheme = baseUrl_.scheme().toLower();
    if (!baseUrl_.isValid() || baseUrl_.host().isEmpty()
        || (scheme != QStringLiteral("http") && scheme != QStringLiteral("https"))) {
        emit requestFailed(endpoint, tr("The Core API URL must be a valid HTTP or HTTPS URL."));
        return;
    }

    constexpr qint64 maxFileBytes = 128LL * 1024 * 1024;
    constexpr qint64 maxBatchBytes = 256LL * 1024 * 1024;
    qint64 batchBytes = 0;
    auto *multiPart = new QHttpMultiPart(QHttpMultiPart::FormDataType);
    const auto appendField = [multiPart](const QByteArray &name, const QByteArray &value) {
        QHttpPart part;
        part.setHeader(QNetworkRequest::ContentDispositionHeader,
                       QVariant(QStringLiteral("form-data; name=\"%1\"").arg(QString::fromLatin1(name))));
        part.setBody(value);
        multiPart->append(part);
    };
    appendField(QByteArrayLiteral("collection"), collection.toUtf8());
    appendField(QByteArrayLiteral("storage_policy"), storagePolicy.toUtf8());
    appendField(QByteArrayLiteral("vision_pass"),
                visionPass ? QByteArrayLiteral("true") : QByteArrayLiteral("false"));

    for (const QString &path : paths) {
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly)) {
            multiPart->deleteLater();
            emit requestFailed(endpoint, tr("Could not read %1: %2").arg(path, file.errorString()));
            return;
        }
        const qint64 size = file.size();
        if (size < 0 || size > maxFileBytes || batchBytes + size > maxBatchBytes) {
            multiPart->deleteLater();
            emit requestFailed(endpoint,
                               tr("%1 exceeds the 128 MiB per-file or 256 MiB batch upload limit.")
                                   .arg(QFileInfo(path).fileName()));
            return;
        }
        batchBytes += size;
        const QByteArray data = file.readAll();
        if (file.error() != QFileDevice::NoError) {
            multiPart->deleteLater();
            emit requestFailed(endpoint, tr("Could not read %1: %2").arg(path, file.errorString()));
            return;
        }

        QHttpPart part;
        const QString disposition = QStringLiteral("form-data; name=\"files\"; filename=\"%1\"")
                                        .arg(QFileInfo(path).fileName().replace(QLatin1Char('"'), QLatin1Char('_')));
        part.setHeader(QNetworkRequest::ContentDispositionHeader, disposition);
        part.setHeader(QNetworkRequest::ContentTypeHeader,
                       QStringLiteral("application/octet-stream"));
        part.setBody(data);
        multiPart->append(part);
    }

    QNetworkRequest request(endpointUrl(baseUrl_, endpoint));
    request.setHeader(QNetworkRequest::UserAgentHeader, QStringLiteral("RomyManager"));
    request.setRawHeader(QByteArrayLiteral("Accept"), QByteArrayLiteral("application/json"));
    QNetworkReply *reply = network_.post(request, multiPart);
    multiPart->setParent(reply);

    auto *timeout = new QTimer(reply);
    timeout->setSingleShot(true);
    connect(timeout, &QTimer::timeout, reply, [reply]() {
        reply->setProperty("romyRequestTimedOut", true);
        reply->abort();
    });
    timeout->start(180000);

    connect(reply, &QNetworkReply::finished, this, [this, reply, timeout, endpoint]() {
        timeout->stop();
        const QByteArray payload = reply->readAll();
        if (reply->property("romyRequestTimedOut").toBool()) {
            emit requestFailed(endpoint, tr("Knowledge intake upload timed out."));
            reply->deleteLater();
            return;
        }
        QJsonParseError parseError;
        const QJsonDocument document = QJsonDocument::fromJson(payload, &parseError);
        if (reply->error() != QNetworkReply::NoError) {
            QString detail = reply->errorString();
            if (document.isObject()) {
                const QString serverError = document.object().value(QStringLiteral("error")).toString();
                if (!serverError.isEmpty()) detail = serverError;
            }
            const int statusCode = reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
            emit requestFailed(endpoint, statusCode > 0
                ? tr("Core returned HTTP %1: %2").arg(statusCode).arg(detail)
                : detail);
            reply->deleteLater();
            return;
        }
        if (parseError.error != QJsonParseError::NoError || !document.isObject()) {
            emit requestFailed(endpoint, tr("Core returned an invalid JSON intake response."));
            reply->deleteLater();
            return;
        }
        const QJsonObject response = document.object();
        if (!response.value(QStringLiteral("ok")).toBool()) {
            emit requestFailed(endpoint, response.value(QStringLiteral("error")).toString(
                tr("Core reported that the intake upload failed.")));
            reply->deleteLater();
            return;
        }
        emit requestSucceeded(endpoint, response);
        reply->deleteLater();
    });
}

void CoreApiClient::sendJsonRequest(const QByteArray &method, const QString &endpoint,
                                    const QJsonObject &body, const QUrlQuery &query)
{
    const QString scheme = baseUrl_.scheme().toLower();
    if (!baseUrl_.isValid()
        || baseUrl_.host().isEmpty()
        || (scheme != QStringLiteral("http") && scheme != QStringLiteral("https"))) {
        emit requestFailed(endpoint,
                           tr("The Core API URL must be a valid HTTP or HTTPS URL."));
        return;
    }

    QNetworkRequest request(endpointUrl(baseUrl_, endpoint, query));
    request.setHeader(QNetworkRequest::UserAgentHeader, QStringLiteral("RomyManager"));
    request.setRawHeader(QByteArrayLiteral("Accept"), QByteArrayLiteral("application/json"));

    const QByteArray payload = body.isEmpty()
        ? QByteArray()
        : QJsonDocument(body).toJson(QJsonDocument::Compact);

    QNetworkReply *reply = nullptr;
    if (method == QByteArrayLiteral("GET")) {
        reply = network_.get(request);
    } else if (method == QByteArrayLiteral("POST")) {
        request.setHeader(QNetworkRequest::ContentTypeHeader,
                          QStringLiteral("application/json"));
        reply = network_.post(request, payload);
    } else if (method == QByteArrayLiteral("PUT")) {
        request.setHeader(QNetworkRequest::ContentTypeHeader,
                          QStringLiteral("application/json"));
        reply = network_.put(request, payload);
    } else if (method == QByteArrayLiteral("PATCH")) {
        request.setHeader(QNetworkRequest::ContentTypeHeader,
                          QStringLiteral("application/json"));
        reply = network_.sendCustomRequest(request, QByteArrayLiteral("PATCH"), payload);
    } else if (method == QByteArrayLiteral("DELETE")) {
        reply = network_.deleteResource(request);
    } else {
        emit requestFailed(endpoint, tr("Unsupported Core API request method."));
        return;
    }

    auto *timeout = new QTimer(reply);
    timeout->setSingleShot(true);
    connect(timeout, &QTimer::timeout, reply, [reply]() {
        reply->setProperty("romyRequestTimedOut", true);
        reply->abort();
    });
    int timeoutMs = 10000;
    if (endpoint.endsWith(QStringLiteral("/models/delete"))) {
        // Core verifies runtime residency, coordinates the shared-store lock,
        // deletes through the provider, and verifies every configured consumer.
        timeoutMs = 240000;
    } else if (endpoint.endsWith(QStringLiteral("/models/install"))) {
        // Core verifies the model is absent from every consumer before creating
        // the asynchronous pull job.
        timeoutMs = 35000;
    } else if (endpoint.endsWith(QStringLiteral("/probe"))
               || endpoint.endsWith(QStringLiteral("/models"))) {
        timeoutMs = 20000;
    } else if (endpoint == QStringLiteral("models/catalog")) {
        timeoutMs = 45000;
    } else if (endpoint == QStringLiteral("models")) {
        timeoutMs = 60000;
    } else if (endpoint == QStringLiteral("catalog/ollama/search")) {
        timeoutMs = 20000;
    } else if (endpoint == QStringLiteral("advisor/review")
               || endpoint == QStringLiteral("memory/consolidate")) {
        timeoutMs = 30000;
    } else if (endpoint == QStringLiteral("advisor/catalog/uninstall")
               || endpoint == QStringLiteral("knowledge/ingest/folder")) {
        timeoutMs = 60000;
    } else if (endpoint == QStringLiteral("router/plan")) {
        timeoutMs = 105000;
    } else if (endpoint == QStringLiteral("arena/snapshot")
               || endpoint == QStringLiteral("arena/review/status")
               || endpoint == QStringLiteral("arena/scorecards/import")
               || endpoint == QStringLiteral("arena/scorecards/apply")
               || endpoint == QStringLiteral("arena/runs")) {
        timeoutMs = endpoint == QStringLiteral("arena/runs") ? 120000 : 90000;
    } else if (endpoint.contains(QStringLiteral("/inference/chat"))
               || endpoint.contains(QStringLiteral("/inference/generate"))) {
        timeoutMs = 6 * 60 * 1000;
    } else if (endpoint.endsWith(QStringLiteral("/start"))) {
        // Core waits for the managed provider endpoint to pass its readiness check.
        timeoutMs = 30000;
    } else if (endpoint.endsWith(QStringLiteral("/stop"))) {
        // Core may wait for graceful process-group shutdown before forcing termination.
        timeoutMs = 15000;
    }
    timeout->start(timeoutMs);

    connect(reply, &QNetworkReply::finished, this, [this, reply, timeout, endpoint]() {
        timeout->stop();
        const QByteArray payload = reply->readAll();

        if (reply->property("romyRequestTimedOut").toBool()) {
            emit requestFailed(endpoint, tr("The request timed out."));
            reply->deleteLater();
            return;
        }

        QJsonParseError parseError;
        const QJsonDocument document = QJsonDocument::fromJson(payload, &parseError);

        if (reply->error() != QNetworkReply::NoError) {
            QString detail = reply->errorString();
            if (document.isObject()) {
                const QString serverError = document.object()
                                                .value(QStringLiteral("error"))
                                                .toString();
                if (!serverError.isEmpty()) {
                    detail = serverError;
                }
            }

            const int statusCode = reply->attribute(
                QNetworkRequest::HttpStatusCodeAttribute).toInt();
            if (statusCode > 0) {
                emit requestFailed(
                    endpoint, tr("Core returned HTTP %1: %2").arg(statusCode).arg(detail));
            } else {
                emit requestFailed(endpoint, detail);
            }

            reply->deleteLater();
            return;
        }

        if (parseError.error != QJsonParseError::NoError || !document.isObject()) {
            emit requestFailed(endpoint, tr("Core returned an invalid JSON response."));
            reply->deleteLater();
            return;
        }

        const QJsonObject response = document.object();
        if (!response.value(QStringLiteral("ok")).toBool()) {
            const QString detail = response.value(QStringLiteral("error")).toString(
                tr("Core reported that the request was not successful."));
            emit requestFailed(endpoint, detail);
            reply->deleteLater();
            return;
        }

        emit requestSucceeded(endpoint, response);
        reply->deleteLater();
    });
}