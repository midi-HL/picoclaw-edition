import {
  IconAlertTriangle,
  IconCheck,
  IconDownload,
  IconMicrophone,
  IconPlayerPlay,
  IconRefresh,
  IconTrash,
} from "@tabler/icons-react"
import { useCallback, useEffect, useRef, useState } from "react"
import { useTranslation } from "react-i18next"
import { toast } from "sonner"

import { PageHeader } from "@/components/page-header"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"

interface ASRModel {
  id: string
  name: string
  size_mb: number
  speed: string
  accuracy: string
  memory: string
  languages: string
  model_type: string
  recommended: boolean
  description: string
  downloaded: boolean
  active: boolean
}

interface ASRStatus {
  platform_supported: boolean
  platform?: string
  installed: boolean
  binary_path: string
  models_dir: string
  downloaded: string[]
  active?: boolean
  asr_source?: string
  global_dir?: string
  is_global?: boolean
  other_instances?: { config_path: string; pid: number }[]
  config?: {
    enabled: boolean
    model_id?: string
    threads?: number
  }
}

interface ProgressState {
  stage: string
  message?: string
  percent?: number
  bytes_done?: number
  bytes_total?: number
  error?: string
}

const IDLE: ProgressState = { stage: "idle" }

export function ASRPage() {
  const { t } = useTranslation()
  const [status, setStatus] = useState<ASRStatus | null>(null)
  const [models, setModels] = useState<ASRModel[]>([])
  const [loading, setLoading] = useState(true)
  const [installProgress, setInstallProgress] =
    useState<ProgressState>(IDLE)
  const [modelProgress, setModelProgress] = useState<
    Record<string, ProgressState>
  >({})
  const [threads, setThreads] = useState(0)
  const [testResult, setTestResult] = useState<{
    text: string
    elapsedMs?: number
    audioSeconds?: number
    rtf?: number
  } | null>(null)
  const [testing, setTesting] = useState(false)
  const [customUrl, setCustomUrl] = useState("")
  const [customName, setCustomName] = useState("")
  const [customType, setCustomType] = useState("")
  const [customProgress, setCustomProgress] = useState<ProgressState>(IDLE)
  const downloads = useRef(new Map<string, AbortController>())

  const refresh = useCallback(async () => {
    try {
      const [s, m] = await Promise.all([
        fetch("/api/asr/local/status").then((r) => r.json()),
        fetch("/api/asr/local/models").then((r) => r.json()),
      ])
      setStatus(s)
      setModels(m.models ?? [])
      if (s.config?.threads) setThreads(s.config.threads)
    } catch (err) {
      toast.error(t("asr.loadFailed"))
      console.error(err)
    } finally {
      setLoading(false)
    }
  }, [t])

  useEffect(() => {
    void refresh()
  }, [refresh])

  useEffect(() => {
    const active = downloads.current
    return () => {
      active.forEach((controller) => controller.abort())
      active.clear()
    }
  }, [])

  // Wait for the server to allocate the task. A guessed task name can
  // return idle or a previous download's result while the POST is in flight.
  const startDownload = async (
    slot: string,
    endpoint: string,
    onUpdate: (p: ProgressState) => void,
    body?: Record<string, string>,
  ) => {
    const active = downloads.current
    if (active.has(slot)) return
    const controller = new AbortController()
    active.set(slot, controller)
    const { signal } = controller
    onUpdate({ stage: "downloading", message: t("asr.preparing") })
    try {
      const res = await fetch(`/api/asr/local/${endpoint}`, {
        method: "POST",
        headers: body ? { "Content-Type": "application/json" } : undefined,
        body: JSON.stringify(body),
        signal,
      })
      if (!res.ok) throw new Error(await res.text())
      const { task, name } = await res.json()
      if (signal.aborted) return
      if (!task) throw new Error(t("asr.failed"))
      if (name && slot === "custom") setCustomName(name)

      const url = `/api/asr/local/progress?task=${encodeURIComponent(task)}`
      while (!signal.aborted) {
        await new Promise((resolve) => window.setTimeout(resolve, 800))
        if (signal.aborted) return
        let progress: ProgressState
        try {
          const response = await fetch(url, { signal })
          if (!response.ok) continue
          progress = await response.json()
        } catch {
          // Retry transient network failures without overlapping polls.
          continue
        }
        if (signal.aborted) return
        onUpdate(progress)
        if (progress.stage === "done") {
          toast.success(t("asr.completed"))
          void refresh()
          return
        }
        if (progress.stage === "error") {
          toast.error(progress.error || t("asr.failed"))
          return
        }
        if (progress.stage === "idle") return
      }
    } catch (err) {
      if (signal.aborted) return
      const message = (err instanceof Error && err.message) || t("asr.failed")
      toast.error(message)
      onUpdate({ stage: "error", error: message })
    } finally {
      if (active.get(slot) === controller) active.delete(slot)
    }
  }

  const installBinary = () =>
    startDownload("binary", "install", setInstallProgress)

  const downloadModel = (id: string) =>
    startDownload(
      `model:${id}`,
      "download-model",
      (prog) => setModelProgress((p) => ({ ...p, [id]: prog })),
      { model_id: id },
    )

  const enableModel = async (id: string, enabled: boolean) => {
    const res = await fetch("/api/asr/local/enable", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ model_id: id, enabled, threads }),
    })
    if (!res.ok) {
      toast.error(await res.text())
      return
    }
    toast.success(enabled ? t("asr.enabled") : t("asr.disabled"))
    void refresh()
  }

  const removeModel = async (id: string) => {
    const res = await fetch("/api/asr/local/uninstall", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ model_id: id }),
    })
    if (!res.ok) {
      toast.error(await res.text())
      return
    }
    toast.success(t("asr.removed"))
    void refresh()
  }

  const downloadCustom = async () => {
    const url = customUrl.trim()
    if (!url) return
    await startDownload("custom", "download-custom", setCustomProgress, {
      url,
      name: customName.trim(),
      model_type: customType,
    })
  }

  const removeRuntime = async (force = false) => {
    const res = await fetch("/api/asr/local/uninstall", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ runtime: true, force }),
    })
    if (!res.ok) {
      toast.error(await res.text())
      return
    }
    const data = await res.json()
    // The install is machine-wide; the server reports other live instances.
    if (data.in_use && !force) {
      const list = (data.instances ?? [])
        .map((i: { config_path: string }) => i.config_path)
        .join("\n")
      const ok = window.confirm(
        `${data.message}\n\n${list}\n\n${t("asr.forceDeleteConfirm")}`,
      )
      if (ok) await removeRuntime(true)
      return
    }
    toast.success(t("asr.runtimeRemoved"))
    void refresh()
  }

  const runTest = async (file: File) => {
    setTesting(true)
    setTestResult(null)
    try {
      const form = new FormData()
      form.append("audio", file)
      const res = await fetch("/api/asr/local/test", {
        method: "POST",
        body: form,
      })
      if (!res.ok) {
        toast.error(await res.text())
        return
      }
      const data = await res.json()
      setTestResult({
        text: data.text ?? "",
        elapsedMs: data.elapsed_ms,
        audioSeconds: data.audio_seconds,
        rtf: data.rtf,
      })
      toast.success(t("asr.testDone"))
    } catch (err) {
      toast.error(String(err))
    } finally {
      setTesting(false)
    }
  }

  const activeModel = models.find((m) => m.active)

  return (
    <div className="bg-background/95 flex h-full flex-col">
      <PageHeader
        title={t("navigation.asr")}
        titleExtra={
          <Button variant="outline" size="sm" onClick={() => void refresh()}>
            <IconRefresh className="mr-1.5 size-4" />
            {t("asr.refresh")}
          </Button>
        }
      />

      <div className="flex-1 overflow-y-auto p-4">
        <div className="mx-auto max-w-4xl space-y-4">
          {loading && <p className="text-muted-foreground">{t("asr.loading")}</p>}

          {status && !status.platform_supported && (
            <Card>
              <CardContent className="flex items-start gap-3 p-4">
                <IconAlertTriangle className="mt-0.5 size-5 text-amber-500" />
                <div>
                  <p className="font-medium">{t("asr.unsupportedTitle")}</p>
                  <p className="text-muted-foreground text-sm">
                    {t("asr.unsupportedBody", { platform: status.platform })}
                  </p>
                </div>
              </CardContent>
            </Card>
          )}

          {status?.platform_supported && (
            <>
              {/* Runtime install */}
              <Card>
                <CardHeader>
                  <CardTitle className="flex items-center gap-2 text-base">
                    <IconMicrophone className="size-4" />
                    {t("asr.runtimeTitle")}
                    {status.installed ? (
                      <Badge variant="secondary">
                        <IconCheck className="mr-1 size-3" />
                        {t("asr.installed")}
                      </Badge>
                    ) : (
                      <Badge variant="outline">{t("asr.notInstalled")}</Badge>
                    )}
                  </CardTitle>
                </CardHeader>
                <CardContent className="space-y-3">
                  <p className="text-muted-foreground text-sm">
                    {t("asr.runtimeHint")}
                  </p>
                  <p className="text-muted-foreground font-mono text-xs break-all">
                    {status.binary_path}
                  </p>

                  <p className="text-muted-foreground text-xs">
                    {status.is_global
                      ? t("asr.globalInstallHint")
                      : t("asr.localInstallHint")}
                  </p>

                  <div className="flex flex-wrap gap-2">
                    {!status.installed && (
                      <Button
                        onClick={() => void installBinary()}
                        disabled={
                          installProgress.stage === "downloading" ||
                          installProgress.stage === "extracting"
                        }
                      >
                        <IconDownload className="mr-1.5 size-4" />
                        {t("asr.installRuntime")}
                      </Button>
                    )}
                    {status.installed && (
                      <Button
                        variant="outline"
                        onClick={() => void removeRuntime()}
                      >
                        <IconTrash className="mr-1.5 size-4" />
                        {t("asr.removeRuntime")}
                      </Button>
                    )}
                  </div>

                  {status.other_instances &&
                    status.other_instances.length > 0 && (
                      <p className="text-muted-foreground text-xs">
                        {t("asr.otherInstances", {
                          count: status.other_instances.length,
                        })}
                      </p>
                    )}

                  {installProgress.stage !== "idle" && (
                    <ProgressBlock progress={installProgress} />
                  )}
                </CardContent>
              </Card>

              {/* Models */}
              <Card>
                <CardHeader>
                  <CardTitle className="text-base">
                    {t("asr.modelsTitle")}
                  </CardTitle>
                </CardHeader>
                <CardContent className="space-y-3">
                  <p className="text-muted-foreground text-sm">
                    {t("asr.modelsHint")}
                  </p>

                  <div className="grid gap-3 md:grid-cols-3">
                    {models.map((m) => (
                      <ModelCard
                        key={m.id}
                        model={m}
                        progress={modelProgress[m.id] ?? IDLE}
                        runtimeInstalled={status.installed}
                        onDownload={() => void downloadModel(m.id)}
                        onEnable={() => void enableModel(m.id, true)}
                        onDisable={() => void enableModel(m.id, false)}
                        onRemove={() => void removeModel(m.id)}
                      />
                    ))}
                  </div>

                  <details className="rounded-md border p-3">
                    <summary className="cursor-pointer text-sm font-medium">
                      {t("asr.customModel")}
                    </summary>
                    <div className="mt-3 space-y-2">
                      <p className="text-muted-foreground text-xs">
                        {t("asr.customModelHint", {
                          dir: status.models_dir,
                        })}
                      </p>
                      <Input
                        value={customUrl}
                        onChange={(e) => setCustomUrl(e.target.value)}
                        placeholder="https://…/model.tar.bz2"
                      />
                      <div className="flex flex-wrap gap-2">
                        <Input
                          value={customName}
                          onChange={(e) => setCustomName(e.target.value)}
                          placeholder={t("asr.customModelName")}
                          className="w-48"
                        />
                        <select
                          value={customType}
                          onChange={(e) => setCustomType(e.target.value)}
                          className="border-input bg-background h-9 rounded-md border px-2 text-sm"
                        >
                          <option value="">
                            {t("asr.customModelAutoType")}
                          </option>
                          <option value="paraformer">paraformer</option>
                          <option value="sensevoice">sensevoice</option>
                          <option value="zipformer-ctc">zipformer-ctc</option>
                          <option value="transducer">transducer</option>
                        </select>
                        <Button
                          onClick={() => void downloadCustom()}
                          disabled={
                            !customUrl.trim() ||
                            customProgress.stage === "downloading" ||
                            customProgress.stage === "extracting"
                          }
                        >
                          <IconDownload className="mr-1.5 size-4" />
                          {t("asr.download")}
                        </Button>
                      </div>
                      {customProgress.stage !== "idle" && (
                        <ProgressBlock progress={customProgress} />
                      )}
                    </div>
                  </details>
                </CardContent>
              </Card>

              {/* Active config + test */}
              <Card>
                <CardHeader>
                  <CardTitle className="text-base">
                    {t("asr.testTitle")}
                  </CardTitle>
                </CardHeader>
                <CardContent className="space-y-3">
                  {!activeModel ? (
                    <p className="text-muted-foreground text-sm">
                      {t("asr.testNeedModel")}
                    </p>
                  ) : (
                    <>
                      <div className="flex items-center gap-3">
                        <span className="text-sm">
                          {t("asr.threads")}
                        </span>
                        <Input
                          type="number"
                          min={0}
                          max={32}
                          value={threads}
                          onChange={(e) =>
                            setThreads(Number(e.target.value) || 0)
                          }
                          className="w-24"
                        />
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() =>
                            void enableModel(activeModel.id, true)
                          }
                        >
                          {t("asr.save")}
                        </Button>
                      </div>

                      <label className="inline-flex cursor-pointer items-center gap-2 rounded-md border px-3 py-2 text-sm">
                        <IconPlayerPlay className="size-4" />
                        {testing ? t("asr.testing") : t("asr.testUpload")}
                        <input
                          type="file"
                          accept="audio/*,.wav,.mp3,.m4a,.ogg,.flac"
                          className="hidden"
                          onChange={(e) => {
                            const f = e.target.files?.[0]
                            e.target.value = ""
                            if (f) void runTest(f)
                          }}
                        />
                      </label>

                      {testResult && (
                        <div className="space-y-2 rounded-md border bg-muted/40 p-3">
                          <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs">
                            {testResult.elapsedMs !== undefined && (
                              <span>
                                <b>{t("asr.testElapsed")}:</b>{" "}
                                {(testResult.elapsedMs / 1000).toFixed(2)}s
                              </span>
                            )}
                            {testResult.audioSeconds !== undefined &&
                              testResult.audioSeconds > 0 && (
                                <span>
                                  <b>{t("asr.testAudioLen")}:</b>{" "}
                                  {testResult.audioSeconds.toFixed(2)}s
                                </span>
                              )}
                            {testResult.rtf !== undefined && (
                              <span>
                                <b>{t("asr.testRTF")}:</b> {testResult.rtf}
                                {testResult.rtf < 1
                                  ? ` (${t("asr.testFasterThanReal")})`
                                  : ""}
                              </span>
                            )}
                          </div>
                          <div className="text-sm whitespace-pre-wrap">
                            {testResult.text}
                          </div>
                        </div>
                      )}
                    </>
                  )}
                </CardContent>
              </Card>
            </>
          )}
        </div>
      </div>
    </div>
  )
}


function Progress({ value }: { value: number }) {
  const pct = Math.max(0, Math.min(100, value))
  return (
    <div className="bg-secondary h-2 w-full overflow-hidden rounded-full">
      <div
        className="bg-primary h-full rounded-full transition-all duration-200"
        style={{ width: `${pct}%` }}
      />
    </div>
  )
}

function ProgressBlock({ progress }: { progress: ProgressState }) {
  const { t } = useTranslation()
  const pct = Math.max(0, Math.min(100, progress.percent ?? 0))
  return (
    <div className="space-y-1">
      <Progress value={pct} />
      <p className="text-muted-foreground text-xs">
        {progress.message || progress.stage}
        {progress.stage === "error" && progress.error
          ? ` — ${progress.error}`
          : ""}
        {progress.stage === "done" ? ` — ${t("asr.completed")}` : ""}
      </p>
    </div>
  )
}

function ModelCard({
  model,
  progress,
  runtimeInstalled,
  onDownload,
  onEnable,
  onDisable,
  onRemove,
}: {
  model: ASRModel
  progress: ProgressState
  runtimeInstalled: boolean
  onDownload: () => void
  onEnable: () => void
  onDisable: () => void
  onRemove: () => void
}) {
  const { t } = useTranslation()
  const busy =
    progress.stage === "downloading" || progress.stage === "extracting"

  return (
    <div
      className={`flex flex-col gap-2 rounded-lg border p-3 ${
        model.active ? "ring-2 ring-primary" : ""
      }`}
    >
      <div className="flex items-start justify-between gap-2">
        <div>
          <p className="text-sm font-semibold">{model.name}</p>
          <p className="text-muted-foreground text-xs">{model.size_mb} MB</p>
        </div>
        {model.recommended && (
          <Badge variant="secondary" className="shrink-0 text-[10px]">
            {t("asr.recommended")}
          </Badge>
        )}
      </div>

      <dl className="text-muted-foreground space-y-0.5 text-xs">
        <div>
          <dt className="inline font-medium">{t("asr.speed")}：</dt>
          <dd className="inline">{model.speed}</dd>
        </div>
        <div>
          <dt className="inline font-medium">{t("asr.accuracy")}：</dt>
          <dd className="inline">{model.accuracy}</dd>
        </div>
        <div>
          <dt className="inline font-medium">{t("asr.memory")}：</dt>
          <dd className="inline">{model.memory}</dd>
        </div>
        <div>
          <dt className="inline font-medium">{t("asr.languages")}：</dt>
          <dd className="inline">{model.languages}</dd>
        </div>
      </dl>

      <p className="text-muted-foreground line-clamp-2 text-xs">
        {model.description}
      </p>

      {busy && <Progress value={Math.max(0, Math.min(100, progress.percent ?? 0))} />}
      {progress.stage === "error" && (
        <p className="text-destructive text-xs">{progress.error}</p>
      )}

      <div className="mt-auto flex flex-wrap gap-1.5 pt-1">
        {!model.downloaded && (
          <Button
            size="sm"
            variant="outline"
            onClick={onDownload}
            disabled={busy || !runtimeInstalled}
          >
            <IconDownload className="mr-1 size-3.5" />
            {busy ? t("asr.downloading") : t("asr.download")}
          </Button>
        )}

        {model.downloaded && !model.active && (
          <Button size="sm" onClick={onEnable}>
            {t("asr.enable")}
          </Button>
        )}

        {model.active && (
          <Button size="sm" variant="secondary" onClick={onDisable}>
            <IconCheck className="mr-1 size-3.5" />
            {t("asr.enabled")}
          </Button>
        )}

        {model.downloaded && (
          <Button size="sm" variant="ghost" onClick={onRemove}>
            <IconTrash className="size-3.5" />
          </Button>
        )}
      </div>
    </div>
  )
}
