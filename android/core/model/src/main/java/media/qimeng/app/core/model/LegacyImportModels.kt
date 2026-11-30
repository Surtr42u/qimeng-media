package media.qimeng.app.core.model

/**
 * POST /authors/import-txt 与 /authors/import-txt/rebuild 的结果消费投影
 * （域类型，feature 层不直接引用生成 SDK 模型）。App 端只消费两计数
 * （成功反馈文案），完整字段集见生成 SDK TxtImportResult。
 */
data class TxtImportSummary(
    /** 导入（或重建关联）的作者数 */
    val authorsImported: Int? = null,
    /** 匹配到的文件数 */
    val filesMatched: Int? = null,
)
