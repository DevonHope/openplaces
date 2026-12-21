package app.openplaces

object Fixtures {
    fun read(name: String): String =
        requireNotNull(javaClass.classLoader?.getResource("fixtures/$name")) { "missing fixture $name" }.readText()

    /** A token in the documented format: op_ + 43 url-safe base64 characters. */
    const val TOKEN = "op_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"
}
