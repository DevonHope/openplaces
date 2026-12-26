package app.openplaces.data

import android.content.Context
import android.database.Cursor
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import java.io.File

/**
 * `offline.db` in the app's private data: the copy of all places and the saved maps. One for
 * the process, shared by the screens and the sync job. Open it off the main thread (opening
 * may migrate it).
 */
class OfflineDb private constructor(context: Context) {
    private val app = context.applicationContext
    private val helper = object : SQLiteOpenHelper(app, NAME, null, CopySchema.VERSION) {
        override fun onConfigure(db: SQLiteDatabase) {
            // The map and search keep reading while the sync writes.
            db.enableWriteAheadLogging()
        }

        override fun onCreate(db: SQLiteDatabase) = CopySchema.statements.forEach(db::execSQL)

        override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) {
            CopySchema.upgrade(oldVersion).forEach(db::execSQL)
            CopySchema.statements.forEach(db::execSQL)
        }
    }

    val copy: PlaceCopy by lazy { PlaceCopy(AndroidSqlDb(helper.writableDatabase)) }

    /** Bytes on disk, including the write-ahead log. */
    fun sizeBytes(): Long {
        val f = app.getDatabasePath(NAME)
        return listOf(f, File(f.path + "-wal"), File(f.path + "-shm")).sumOf { if (it.exists()) it.length() else 0L }
    }

    companion object {
        const val NAME = "offline.db"

        @android.annotation.SuppressLint("StaticFieldLeak") // the application context only
        @Volatile private var instance: OfflineDb? = null

        fun get(context: Context): OfflineDb =
            instance ?: synchronized(this) { instance ?: OfflineDb(context).also { instance = it } }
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
