package app.openplaces.data

import android.content.Context
import android.database.Cursor
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import java.io.File

/** The offline database file, `offline.db` in the app's private data. */
class OfflineDbHelper(context: Context) : SQLiteOpenHelper(context.applicationContext, NAME, null, OfflineSchema.VERSION) {
    init {
        // Reads (the map, search) keep working while a region is being imported.
        setWriteAheadLoggingEnabled(true)
    }

    override fun onCreate(db: SQLiteDatabase) {
        OfflineSchema.statements.forEach(db::execSQL)
    }

    override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) {
        OfflineSchema.upgrade(oldVersion).forEach(db::execSQL)
        OfflineSchema.statements.forEach(db::execSQL)
    }

    /** Bytes on disk, including the write-ahead log. */
    fun sizeBytes(context: Context): Long {
        val f = context.getDatabasePath(NAME)
        return listOf(f, File(f.path + "-wal"), File(f.path + "-shm")).sumOf { if (it.exists()) it.length() else 0L }
    }

    companion object {
        const val NAME = "offline.db"
    }
}

class AndroidSqlDb(private val db: SQLiteDatabase) : SqlDb {
    override fun execute(sql: String, vararg args: Any?) = db.execSQL(sql, args)

    override fun <T> query(sql: String, vararg args: Any?, row: (SqlRow) -> T): List<T> =
        db.rawQuery(sql, args.map { it?.toString() }.toTypedArray()).use { c ->
            val wrapped = CursorRow(c)
            buildList { while (c.moveToNext()) add(row(wrapped)) }
        }

    override fun <T> transaction(block: () -> T): T {
        db.beginTransaction()
        try {
            val result = block()
            db.setTransactionSuccessful()
            return result
        } finally {
            db.endTransaction()
        }
    }

    private class CursorRow(private val c: Cursor) : SqlRow {
        override fun string(i: Int): String? = if (c.isNull(i)) null else c.getString(i)
        override fun long(i: Int): Long? = if (c.isNull(i)) null else c.getLong(i)
        override fun double(i: Int): Double? = if (c.isNull(i)) null else c.getDouble(i)
    }
}
