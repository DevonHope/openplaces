package app.openplaces

import app.openplaces.data.SqlDb
import app.openplaces.data.SqlRow
import java.sql.Connection
import java.sql.DriverManager
import java.sql.PreparedStatement
import java.sql.ResultSet
import java.sql.Types

/**
 * The offline store's SqlDb on desktop SQLite (sqlite-jdbc), in memory. Like Android's
 * rawQuery, query arguments are bound as text; execute arguments keep their types.
 */
class JdbcSqlDb(path: String = ":memory:") : SqlDb, AutoCloseable {
    private val conn: Connection = DriverManager.getConnection("jdbc:sqlite:$path")

    /** Prepared statements are reused, as Android's SQLiteConnection does. */
    private val cache = HashMap<String, PreparedStatement>()

    override fun execute(sql: String, vararg args: Any?) {
        // VACUUM needs no other statement open (Android finalizes its statements; JDBC keeps them).
        if (sql.startsWith("VACUUM")) {
            cache.values.forEach { it.close() }
            cache.clear()
        }
        val st = cache.getOrPut(sql) { conn.prepareStatement(sql) }
        st.clearParameters()
        args.forEachIndexed { i, a -> bindTyped(st, i + 1, a) }
        st.execute()
    }

    override fun <T> query(sql: String, vararg args: Any?, row: (SqlRow) -> T): List<T> =
        conn.prepareStatement(sql).use { st ->
            args.forEachIndexed { i, a -> st.setString(i + 1, a?.toString()) }
            st.executeQuery().use { rs ->
                val r = Row(rs)
                buildList { while (rs.next()) add(row(r)) }
            }
        }

    override fun <T> transaction(block: () -> T): T {
        if (!conn.autoCommit) return block()
        conn.autoCommit = false
        try {
            val result = block()
            conn.commit()
            return result
        } catch (e: Throwable) {
            conn.rollback()
            throw e
        } finally {
            conn.autoCommit = true
        }
    }

    override fun close() {
        cache.values.forEach { it.close() }
        conn.close()
    }

    private fun bindTyped(st: PreparedStatement, i: Int, a: Any?) {
        when (a) {
            null -> st.setNull(i, Types.NULL)
            is Int -> st.setLong(i, a.toLong())
            is Long -> st.setLong(i, a)
            is Double -> st.setDouble(i, a)
            is Float -> st.setDouble(i, a.toDouble())
            is Boolean -> st.setLong(i, if (a) 1 else 0)
            else -> st.setString(i, a.toString())
        }
    }

    private class Row(private val rs: ResultSet) : SqlRow {
        override fun string(i: Int): String? = rs.getString(i + 1)
        override fun long(i: Int): Long? = rs.getLong(i + 1).takeUnless { rs.wasNull() }
        override fun double(i: Int): Double? = rs.getDouble(i + 1).takeUnless { rs.wasNull() }
    }
}
