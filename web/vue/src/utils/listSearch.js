const own = (value, key) => Object.prototype.hasOwnProperty.call(value, key)

export default function listSearch (fields = {}) {
  const normalize = (value, type) => {
    if (Array.isArray(value)) value = value.at(-1)
    if (value == null || !['number', 'string'].includes(typeof value)) return ''
    if (type === Number) {
      const parsed = Number(value)
      return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : ''
    }
    return String(value).trim()
  }

  const pageSize = value => [10, 20, 30, 40, 50, 100].includes(Number(value)) ? Number(value) : 20

  return {
    data: () => ({ listSearchRoute: null, listSearchApplied: null, listSearchFallback: null }),
    created () {
      this.listSearchRoute = this.$route.name
      this.restoreSearch()
    },
    watch: {
      '$route.query' () {
        if (this.$route.name === this.listSearchRoute) this.restoreSearch()
      }
    },
    methods: {
      listSearchKey () {
        const {uid, token} = this.$store.getters.user
        return token && uid ? `gocron:list-search:v1:${encodeURIComponent(uid)}:${this.listSearchRoute}` : null
      },
      readSearch () {
        try {
          const key = this.listSearchKey()
          if (this.listSearchFallback) return this.listSearchFallback
          return key ? JSON.parse(localStorage.getItem(key)) || {} : {}
        } catch {
          return {}
        }
      },
      writeSearch (values) {
        try {
          const key = this.listSearchKey()
          if (key) localStorage.setItem(key, JSON.stringify(values))
          else this.listSearchFallback = values
        } catch {
          // If storage is blocked or full, searching still works for this visit.
          this.listSearchFallback = values
        }
      },
      restoreSearch () {
        const saved = this.readSearch()
        const {query} = this.$route
        for (const [key, type] of Object.entries(fields)) {
          this.searchParams[key] = normalize(own(query, key) ? query[key] : saved[key], type)
        }
        this.searchParams.page_size = pageSize(own(query, 'page_size') ? query.page_size : saved.page_size)
        this.searchParams.page = 1
        this.applyListSearch()
      },
      applyListSearch () {
        this.listSearchApplied = {...this.searchParams}
        this.search()
      },
      submitSearch () {
        const values = {page_size: this.searchParams.page_size}
        for (const key of Object.keys(fields)) values[key] = this.searchParams[key]
        this.writeSearch(values)
        this.searchParams.page = 1
        if (Object.keys(fields).some(key => own(this.$route.query, key)) || own(this.$route.query, 'page_size')) {
          this.clearSearchQuery()
        } else {
          this.applyListSearch()
        }
      },
      clearSearchQuery () {
        const query = {...this.$route.query}
        for (const key of [...Object.keys(fields), 'page_size']) delete query[key]
        this.$router.replace({query})
      },
      resetSearch () {
        for (const key of Object.keys(fields)) this.searchParams[key] = ''
        this.submitSearch()
      },
      changePage (page) {
        if (page === this.searchParams.page) return
        this.searchParams.page = page
        this.listSearchApplied.page = page
        this.search()
      },
      changePageSize (size) {
        if (size === this.searchParams.page_size) return
        this.searchParams.page_size = size
        this.searchParams.page = 1
        this.listSearchApplied.page_size = size
        this.listSearchApplied.page = 1
        const saved = this.readSearch()
        const values = {page_size: size}
        for (const [key, type] of Object.entries(fields)) values[key] = normalize(saved[key], type)
        this.writeSearch(values)
        if (own(this.$route.query, 'page_size')) {
          this.$router.replace({query: {...this.$route.query, page_size: String(size)}})
        } else {
          this.search()
        }
      }
    }
  }
}
